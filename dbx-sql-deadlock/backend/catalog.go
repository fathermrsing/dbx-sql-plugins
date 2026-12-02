package main

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// All IDs remain decimal strings except database_id (SQL Server int). In
// particular, HoBT bigint values must never travel through a JS float.
type NameResolution struct {
	Kind         string `json:"kind,omitempty"`
	Status       string `json:"status"`
	DatabaseID   int    `json:"databaseId"`
	DatabaseName string `json:"databaseName,omitempty"`
	SchemaName   string `json:"schemaName,omitempty"`
	ObjectName   string `json:"objectName,omitempty"`
	ObjectType   string `json:"objectType,omitempty"`
	IndexName    string `json:"indexName,omitempty"`
	IndexID      int    `json:"indexId"`
	IndexType    string `json:"indexType,omitempty"`
	Partition    int    `json:"partition"`
	HoBTID       string `json:"hobtId,omitempty"`
	ObjectID     string `json:"objectId,omitempty"`
	LookupAt     string `json:"lookupAt,omitempty"`
	Note         string `json:"note,omitempty"`
}
type catalogKey struct {
	db       int
	kind, id string
}
type binding struct {
	key  catalogKey
	dest *NameResolution
}

var decimalID = regexp.MustCompile(`^[0-9]+$`)
var keyWait = regexp.MustCompile(`(?i)^KEY:\s*([0-9]+):([0-9]+)(?:\s*\([0-9a-f]+\))?\s*$`)
var objectWait = regexp.MustCompile(`(?i)^OBJECT:\s*([0-9]+):([0-9]+):[0-9]+\s*$`)
var pageWait = regexp.MustCompile(`(?i)^(?:PAGE|RID):\s*([0-9]+):[0-9]+:[0-9]+(?::[0-9]+)?\s*$`)

func positiveID(raw string, bits int) (string, bool) {
	if len(raw) > 20 || !decimalID.MatchString(raw) {
		return "", false
	}
	n, err := strconv.ParseInt(raw, 10, bits)
	if err != nil || n <= 0 {
		return "", false
	}
	return strconv.FormatInt(n, 10), true
}
func databaseID(raw string) (int, bool) {
	id, ok := positiveID(raw, 32)
	if !ok {
		return 0, false
	}
	n, _ := strconv.Atoi(id)
	return n, true
}
func waitKey(raw string) (catalogKey, bool) {
	if len(raw) > 512 {
		return catalogKey{}, false
	}
	raw = strings.TrimSpace(raw)
	for _, item := range []struct {
		re   *regexp.Regexp
		kind string
		bits int
	}{{keyWait, "hobt", 64}, {objectWait, "object", 32}} {
		m := item.re.FindStringSubmatch(raw)
		if m != nil {
			db, ok := databaseID(m[1])
			id, valid := positiveID(m[2], item.bits)
			return catalogKey{db, item.kind, id}, ok && valid
		}
	}
	if m := pageWait.FindStringSubmatch(raw); m != nil {
		db, ok := databaseID(m[1])
		return catalogKey{db, "database", ""}, ok
	}
	return catalogKey{}, false
}
func newResolution(k catalogKey) *NameResolution {
	n := &NameResolution{Status: "pending", DatabaseID: k.db, IndexID: -1, Kind: k.kind}
	if k.kind == "hobt" {
		n.HoBTID = k.id
	}
	if k.kind == "object" {
		n.ObjectID = k.id
	}
	return n
}
func resourceKey(r Resource, waiters map[string][]catalogKey) (catalogKey, string) {
	db := 0
	var valid bool
	if raw := r.Attrs["dbid"]; raw != "" {
		db, valid = databaseID(raw)
		if !valid {
			return catalogKey{}, "XML 数据库 ID 无效，未尝试目录查询"
		}
	}
	if r.Kind == "objectlock" && r.Attrs["objid"] != "" {
		id, ok := positiveID(r.Attrs["objid"], 32)
		if !ok {
			return catalogKey{}, "XML 对象 ID 无效"
		}
		if db > 0 {
			return catalogKey{db, "object", id}, ""
		}
	}
	hobt := ""
	if raw := r.Attrs["hobtid"]; raw != "" {
		id, ok := positiveID(raw, 64)
		if !ok {
			return catalogKey{}, "XML HoBT ID 无效，未将其转换为浮点数或猜测对象"
		}
		hobt = id
		if db > 0 {
			return catalogKey{db, "hobt", hobt}, ""
		}
	}
	// Infer a missing KEY identifier only from explicit waiter edges and matching
	// KEY waitresource strings, never from currentdb or a PAGE/RID page number.
	if strings.EqualFold(r.Kind, "keylock") {
		keys := map[catalogKey]bool{}
		for _, k := range waiters[r.ID] {
			if k.kind == "hobt" && (db == 0 || k.db == db) && (hobt == "" || k.id == hobt) {
				keys[k] = true
			}
		}
		if len(keys) == 1 {
			for k := range keys {
				return k, ""
			}
		}
		if len(keys) > 1 {
			return catalogKey{}, "等待者指向多个不同 KEY 标识，未猜测锁资源归属"
		}
	}
	if db > 0 {
		return catalogKey{db, "database", ""}, ""
	}
	return catalogKey{}, "缺少可确认的数据库/HoBT/对象标识；保留 XML 名称和内部信息"
}
func serverMatches(row, identity Row) bool {
	return field(row, "server_name") == field(identity, "server_name") && field(row, "login_name") == field(identity, "login_name")
}
func databaseCatalogSQL(ids []int) string {
	parts := []string{}
	for _, id := range ids {
		parts = append(parts, strconv.Itoa(id))
	}
	contextCols := `CAST(SERVERPROPERTY('ServerName') AS nvarchar(256)) AS server_name,ORIGINAL_LOGIN() AS login_name`
	return `SELECT N'context' AS lookup_kind,CAST(NULL AS int) AS database_id,CAST(NULL AS nvarchar(128)) AS database_name,CAST(NULL AS int) AS has_access,` + contextCols + ` UNION ALL SELECT N'database',d.database_id,d.name,HAS_DBACCESS(d.name),` + contextCols + ` FROM sys.databases AS d WHERE d.database_id IN (` + strings.Join(parts, ",") + `);`
}

// DBX batch responses are capped at 100 rows per statement. Reserve one
// row for context and leave headroom; never use a truncated catalog result.
const catalogBatchSize = 90

func partitionCatalogSQL(keys []catalogKey) string {
	hobts, objects := []string{}, []string{}
	for _, k := range keys {
		if k.kind == "hobt" {
			hobts = append(hobts, "CONVERT(bigint,"+literal(k.id)+")")
		}
		if k.kind == "object" {
			objects = append(objects, k.id)
		}
	}
	ctx := `DB_ID() AS database_id,DB_NAME() AS database_name,CAST(SERVERPROPERTY('ServerName') AS nvarchar(256)) AS server_name,ORIGINAL_LOGIN() AS login_name`
	sql := `SELECT N'context' AS lookup_kind,CAST(NULL AS varchar(32)) AS hobt_id,CAST(NULL AS int) AS object_id,CAST(NULL AS nvarchar(128)) AS schema_name,CAST(NULL AS nvarchar(128)) AS object_name,CAST(NULL AS nvarchar(60)) AS object_type,CAST(NULL AS int) AS index_id,CAST(NULL AS nvarchar(128)) AS index_name,CAST(NULL AS nvarchar(60)) AS index_type,CAST(NULL AS int) AS partition_number,` + ctx
	if len(hobts) > 0 {
		sql += ` UNION ALL SELECT N'hobt',CONVERT(varchar(32),p.hobt_id),p.object_id,s.name,o.name,o.type_desc,p.index_id,i.name,i.type_desc,p.partition_number,` + ctx + ` FROM sys.partitions AS p JOIN sys.objects AS o ON o.object_id=p.object_id JOIN sys.schemas AS s ON s.schema_id=o.schema_id LEFT JOIN sys.indexes AS i ON i.object_id=p.object_id AND i.index_id=p.index_id WHERE p.hobt_id IN (` + strings.Join(hobts, ",") + `)`
	}
	if len(objects) > 0 {
		sql += ` UNION ALL SELECT N'object',CAST(NULL AS varchar(32)),o.object_id,s.name,o.name,o.type_desc,CAST(NULL AS int),CAST(NULL AS nvarchar(128)),CAST(NULL AS nvarchar(60)),CAST(NULL AS int),` + ctx + ` FROM sys.objects AS o JOIN sys.schemas AS s ON s.schema_id=o.schema_id WHERE o.object_id IN (` + strings.Join(objects, ",") + `)`
	}
	return sql + `;`
}
func catalogRows(ctx context.Context, m *MCP, t Target, database, sql string) ([]Row, error) {
	rs, err := m.readBatch(ctx, t.ConnectionID, database, sql)
	if err != nil {
		return nil, err
	}
	return rows(rs)
}
func (e *Engine) resolveNames(ctx context.Context, m *MCP, t Target, identity Row, graphs []Graph) []string {
	if field(identity, "server_name") == "" || field(identity, "login_name") == "" {
		return []string{"缺少完整实例/登录身份，未进行当前目录解析。"}
	}
	bindings := []binding{}
	unique := map[catalogKey]bool{}
	for gi := range graphs {
		g := &graphs[gi]
		processKeys := map[string]catalogKey{}
		waiters := map[string][]catalogKey{}
		for pi := range g.Processes {
			p := &g.Processes[pi]
			if k, ok := waitKey(p.Attrs["waitresource"]); ok {
				processKeys[p.ID] = k
				p.WaitResolved = newResolution(k)
				bindings = append(bindings, binding{k, p.WaitResolved})
				unique[k] = true
			}
		}
		for _, edge := range g.Edges {
			if edge.Kind == "waiter" {
				if k, ok := processKeys[edge.Process]; ok {
					waiters[edge.Resource] = append(waiters[edge.Resource], k)
				}
			}
		}
		for ri := range g.Resources {
			r := &g.Resources[ri]
			k, note := resourceKey(*r, waiters)
			if note != "" {
				r.Resolved = &NameResolution{Status: "unsupported", IndexID: -1, Note: note}
				continue
			}
			r.Resolved = newResolution(k)
			bindings = append(bindings, binding{k, r.Resolved})
			unique[k] = true
		}
	}
	if len(bindings) == 0 {
		return nil
	}
	lookupAt := time.Now().UTC().Format(time.RFC3339)
	warnings := []string{}
	for i := range graphs {
		graphs[i].CatalogNote = "库/表/索引名称为本次读取的当前目录映射，不保证与死锁发生时相同；原始 XML、ID 和捕获名称均未覆盖。查询时间：" + lookupAt
	}
	keys := []catalogKey{}
	for k := range unique {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		a, b := keys[i], keys[j]
		if a.db != b.db {
			return a.db < b.db
		}
		if a.kind != b.kind {
			return a.kind < b.kind
		}
		return a.id < b.id
	})
	resolved := map[catalogKey]NameResolution{}
	groups := map[int][]catalogKey{}
	dbids := []int{}
	for i, k := range keys {
		n := *newResolution(k)
		n.LookupAt = lookupAt
		n.Status = "limit"
		n.Note = "目录解析额度：每次最多16个数据库、256个唯一标识；未解析部分保留内部ID"
		resolved[k] = n
		if i >= 256 {
			continue
		}
		if _, ok := groups[k.db]; !ok {
			if len(dbids) >= 16 {
				continue
			}
			dbids = append(dbids, k.db)
		}
		groups[k.db] = append(groups[k.db], k)
	}
	apply := func() {
		for _, b := range bindings {
			n := resolved[b.key]
			*b.dest = n
		}
	}
	metadataCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	databaseRows, err := catalogRows(metadataCtx, m, t, "master", databaseCatalogSQL(dbids))
	if err != nil {
		for _, ks := range groups {
			for _, k := range ks {
				n := resolved[k]
				n.Status = "query_failed"
				n.Note = "数据库目录查询失败：" + shorten(err.Error(), 250)
				resolved[k] = n
			}
		}
		apply()
		return []string{"目录名称解析失败，已保留死锁图与原始ID；未授予额外权限。"}
	}
	contextRows := 0
	for _, r := range databaseRows {
		if !serverMatches(r, identity) {
			err = fmt.Errorf("连接实例或登录在解析期间改变")
			break
		}
		if field(r, "lookup_kind") == "context" {
			contextRows++
		}
	}
	if err != nil || contextRows != 1 {
		for _, ks := range groups {
			for _, k := range ks {
				n := resolved[k]
				n.Status = "context_mismatch"
				n.Note = "数据库目录响应的实例/登录与捕获实例不一致，未套用名称"
				resolved[k] = n
			}
		}
		apply()
		return []string{"目录上下文核验未通过，资源保留原始ID，不套用其他实例的名称。"}
	}
	for _, db := range dbids {
		ks := groups[db]
		matches := []Row{}
		for _, r := range databaseRows {
			id, _ := databaseID(field(r, "database_id"))
			if field(r, "lookup_kind") == "database" && id == db {
				matches = append(matches, r)
			}
		}
		for _, k := range ks {
			n := resolved[k]
			n.Status = "not_found"
			n.Note = "数据库不在可见目录中；可能不存在或当前登录不可见"
			if len(matches) > 1 {
				n.Status = "ambiguous"
				n.Note = "同一数据库 ID 返回多条目录记录，未套用任意名称"
			}
			resolved[k] = n
		}
		if len(matches) != 1 {
			continue
		}
		dbrow := matches[0]
		name := field(dbrow, "database_name")
		if name == "" {
			continue
		}
		queryKeys := []catalogKey{}
		for _, k := range ks {
			n := resolved[k]
			n.DatabaseName = name
			n.Status = "database_only"
			n.Note = "只解析了数据库名称，未据页面/行号猜测表或索引"
			if field(dbrow, "has_access") != "1" {
				n.Status = "no_access"
				n.Note = "数据库可见，但当前登录不能进入该库，表与索引未解析"
			} else if k.kind != "database" {
				queryKeys = append(queryKeys, k)
				n.Status = "not_found"
				n.Note = "当前目录未命中该ID；可能发生过重建/删除/ID变化，或元数据权限不可见"
			}
			resolved[k] = n
		}
		failed := false
		for start := 0; start < len(queryKeys); start += catalogBatchSize {
			end := min(start+catalogBatchSize, len(queryKeys))
			if !resolveCatalogChunk(metadataCtx, m, t, identity, db, name, queryKeys[start:end], resolved) {
				failed = true
			}
		}
		if failed {
			warnings = append(warnings, "数据库 "+name+" 的部分或全部表/索引解析失败；死锁图未丢弃。请查看资源详情中的原因。")
		}
	}
	apply()
	return warnings
}

func resolveCatalogChunk(metadataCtx context.Context, m *MCP, t Target, identity Row, db int, name string, queryKeys []catalogKey, resolved map[catalogKey]NameResolution) bool {
	data, queryErr := catalogRows(metadataCtx, m, t, name, partitionCatalogSQL(queryKeys))
	contextRows := 0
	if queryErr == nil {
		for _, r := range data {
			got, _ := databaseID(field(r, "database_id"))
			if !serverMatches(r, identity) || got != db || field(r, "database_name") != name {
				queryErr = fmt.Errorf("当前查询未处于预期数据库/实例/登录")
				break
			}
			if field(r, "lookup_kind") == "context" {
				contextRows++
			}
		}
		if contextRows != 1 && queryErr == nil {
			queryErr = fmt.Errorf("目录上下文确认行缺失或不唯一")
		}
	}
	if queryErr != nil {
		for _, k := range queryKeys {
			n := resolved[k]
			n.Status = "query_failed"
			n.Note = shorten(queryErr.Error(), 250)
			resolved[k] = n
		}
		return false
	}
	for _, k := range queryKeys {
		rowsForKey := []Row{}
		for _, r := range data {
			if field(r, "lookup_kind") != k.kind {
				continue
			}
			id := field(r, "object_id")
			if k.kind == "hobt" {
				id = field(r, "hobt_id")
			}
			if id == k.id {
				rowsForKey = append(rowsForKey, r)
			}
		}
		if len(rowsForKey) != 1 {
			if len(rowsForKey) > 1 {
				n := resolved[k]
				n.Status = "ambiguous"
				n.Note = "同一标识返回多条目录记录，未选择任意一条"
				resolved[k] = n
			}
			continue
		}
		r := rowsForKey[0]
		n := resolved[k]
		n.SchemaName = field(r, "schema_name")
		n.ObjectName = field(r, "object_name")
		n.ObjectType = field(r, "object_type")
		n.ObjectID = field(r, "object_id")
		_, validObject := positiveID(n.ObjectID, 32)
		if n.SchemaName == "" || n.ObjectName == "" || !validObject {
			n = resolved[k]
			n.Status = "invalid_metadata"
			n.Note = "目录已返回匹配行，但架构名、对象名或对象 ID 缺失/格式不合法；未套用该行"
			resolved[k] = n
			continue
		}
		n.Status = "resolved"
		n.Note = "当前目录只读解析；不是对历史对象身份的保证"
		if k.kind == "hobt" {
			indexID, indexErr := strconv.ParseInt(field(r, "index_id"), 10, 32)
			part, partOK := positiveID(field(r, "partition_number"), 32)
			if indexErr != nil || indexID < 0 || !partOK {
				n.Status = "partial"
				n.Note = "表已解析，目录响应的索引/分区标识不完整"
				resolved[k] = n
				continue
			}
			n.IndexID = int(indexID)
			n.IndexName = field(r, "index_name")
			n.IndexType = field(r, "index_type")
			n.Partition, _ = strconv.Atoi(part)
			if n.IndexID != 0 && n.IndexName == "" {
				n.Status = "partial"
				n.Note = "表已解析，但索引名称未返回或不可见"
			}
		}
		resolved[k] = n
	}
	return true
}
