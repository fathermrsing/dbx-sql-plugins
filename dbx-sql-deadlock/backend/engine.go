package main

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"
)

type Target struct {
	Endpoint         string `json:"endpoint"`
	ConnectionID     string `json:"connectionId"`
	AllowPrivateHTTP bool   `json:"allowPrivateHTTP"`
}
type Row map[string]any
type Engine struct {
	vault     tokenVault
	dataMu    sync.Mutex
	snapshots map[string]*snapshot
	uploads   map[string]*upload
}
type Result struct {
	Evidence  []Evidence `json:"evidence"`
	RawOnly   bool       `json:"rawOnly"`
	Identity  Row        `json:"identity"`
	Graphs    []Graph    `json:"graphs"`
	Warnings  []string   `json:"warnings"`
	Source    string     `json:"source"`
	Truncated bool       `json:"truncated"`
}

func field(r Row, k string) string {
	if r[k] == nil {
		return ""
	}
	return fmt.Sprint(r[k])
}
func rows(rs []BatchResult) ([]Row, error) {
	if len(rs) != 1 {
		return nil, errors.New("预期单一查询结果；响应形状不兼容")
	}
	b := rs[0]
	if b.Truncated || b.HasMore {
		return nil, errors.New("DBX 返回截断/分页结果，不能可靠解析完整 XML；请缩小数据范围或导入完整 XDL")
	}
	names := map[string]bool{}
	for _, c := range b.Columns {
		if names[c] {
			return nil, errors.New("结果列名重复")
		}
		names[c] = true
	}
	out := []Row{}
	for _, v := range b.Rows {
		if len(v) != len(b.Columns) {
			return nil, errors.New("结果行列数不一致")
		}
		r := Row{}
		for i, c := range b.Columns {
			r[c] = v[i]
		}
		out = append(out, r)
	}
	return out, nil
}

const identitySQL = `SELECT CAST(SERVERPROPERTY('ServerName') AS nvarchar(256)) AS server_name,CAST(SERVERPROPERTY('ProductVersion') AS nvarchar(128)) AS product_version,CAST(SERVERPROPERTY('Edition') AS nvarchar(256)) AS edition,CAST(SERVERPROPERTY('EngineEdition') AS int) AS engine_edition,ORIGINAL_LOGIN() AS login_name,DB_NAME() AS database_name;`
const targetsSQL = `SELECT s.name AS session_name,t.target_name,CAST(t.target_data AS nvarchar(max)) AS target_data FROM sys.dm_xe_sessions AS s JOIN sys.dm_xe_session_targets AS t ON t.event_session_address=s.address WHERE s.name=N'system_health' AND t.target_name IN (N'ring_buffer',N'event_file');`

func literal(s string) string { return "N'" + strings.ReplaceAll(s, "'", "''") + "'" }

var windowsPath = regexp.MustCompile(`^[A-Za-z]:[\\/]`)

func fileQuery(path string, limit int) (string, error) {
	if limit < 1 || limit > 200 {
		return "", errors.New("记录数范围为 1..200")
	}
	if len(path) > 2048 || strings.ContainsAny(path, "\x00\r\n*?") || strings.HasPrefix(path, `\\`) || strings.HasPrefix(path, "//") || !(windowsPath.MatchString(path) || strings.HasPrefix(path, "/")) || !strings.HasSuffix(strings.ToLower(path), ".xel") {
		return "", errors.New("只读取 system_health 发现的服务器本地 .xel 文件；不支持 UNC、URL 或通配路径")
	}
	return fmt.Sprintf("SELECT TOP (%d) CAST(event_data AS nvarchar(max)) AS event_xml,file_name,file_offset FROM sys.fn_xe_file_target_read_file(%s,NULL,NULL,NULL) WHERE object_name=N'xml_deadlock_report' ORDER BY file_offset DESC;", limit+1, literal(path)), nil
}
func query(ctx context.Context, m *MCP, t Target, sql string) ([]Row, error) {
	rs, err := m.readBatch(ctx, t.ConnectionID, "master", sql)
	if err != nil {
		return nil, err
	}
	return rows(rs)
}
func (e *Engine) openMCP(ctx context.Context, t Target, token string) (*MCP, error) {
	if strings.TrimSpace(t.ConnectionID) == "" || len(t.ConnectionID) > 256 {
		return nil, errors.New("请选择 DBX SQL Server 连接")
	}
	endpoint, err := parseEndpoint(t.Endpoint)
	if err != nil {
		return nil, err
	}
	if err := endpoint.checkConsent(t.AllowPrivateHTTP); err != nil {
		return nil, err
	}
	token, err = e.resolveToken(endpoint, token)
	if err != nil {
		return nil, err
	}
	m, err := newMCP(endpoint, token)
	if err != nil {
		return nil, err
	}
	if err := m.initialize(ctx); err != nil {
		m.close()
		return nil, err
	}
	return m, nil
}

func readIdentity(ctx context.Context, m *MCP, t Target) (Row, error) {
	identity, err := query(ctx, m, t, identitySQL)
	if err != nil {
		return nil, err
	}
	if len(identity) != 1 || field(identity[0], "server_name") == "" || field(identity[0], "database_name") != "master" {
		return nil, errors.New("无法确认 SQL Server 实例及 master 上下文")
	}
	return identity[0], nil
}

func (e *Engine) read(ctx context.Context, t Target, token, source string, limit int) (Result, error) {
	return e.readWithOptions(ctx, t, token, source, limit, ReadOptions{})
}

type ReadOptions struct {
	ResolveNames bool
	LegacyXML    bool
	RawOnly      bool
}

func (e *Engine) readWithOptions(ctx context.Context, t Target, token, source string, limit int, options ReadOptions) (Result, error) {
	out := Result{Graphs: []Graph{}, Evidence: []Evidence{}, RawOnly: options.RawOnly, Warnings: []string{"历史死锁是已发生事件的快照，不代表这些会话目前仍在阻塞。system_health 会覆盖旧记录，无法保证完整历史。"}, Source: source}
	if source != "ring" && source != "file" {
		return out, errors.New("未知读取来源")
	}
	if limit < 1 || limit > 200 {
		return out, errors.New("记录数范围为 1..200")
	}
	m, err := e.openMCP(ctx, t, token)
	if err != nil {
		return out, err
	}
	defer m.close()
	identity, err := readIdentity(ctx, m, t)
	if err != nil {
		return out, err
	}
	out.Identity = identity
	major, _ := strconv.Atoi(strings.Split(field(out.Identity, "product_version"), ".")[0])
	if major < 10 {
		return out, errors.New("仅支持 SQL Server 2008 及以上；可使用离线 XML 导入")
	}
	if field(out.Identity, "engine_edition") == "5" {
		return out, errors.New("此版面向 SQL Server 实例，不支持 Azure SQL Database 的实例级 system_health；可导入 XML")
	}
	if major == 10 {
		out.Warnings = append(out.Warnings, "SQL Server 2008/R2：RTM/早期补丁可能生成格式异常的 XML。可手动启用兼容模式；非已知损坏仍拒绝解析。")
	}
	targets, err := query(ctx, m, t, targetsSQL)
	if err != nil {
		return out, fmt.Errorf("无法读取 system_health；请核对 VIEW SERVER STATE（SQL Server 2022+ 通常为 VIEW SERVER PERFORMANCE STATE）等权限：%w", err)
	}
	if len(targets) == 0 {
		return out, errors.New("未发现正在运行且对当前登录可见的 system_health 目标；不能据此断言没有死锁。插件不会自动启动或创建采集会话")
	}
	wanted := "ring_buffer"
	if source == "file" {
		wanted = "event_file"
	}
	found := false
	for _, row := range targets {
		if field(row, "target_name") != wanted {
			continue
		}
		found = true
		raw := field(row, "target_data")
		if source == "ring" {
			if options.RawOnly {
				out.Evidence = mergeEvidence(out.Evidence, capture(raw, "system_health / ring_buffer 原始捕获文本", nil))
				continue
			}
			parsed, er := parseCompatible(raw, "system_health / ring_buffer", options.LegacyXML)
			if er != nil {
				return out, er
			}
			out.Graphs = append(out.Graphs, parsed.Graphs...)
			out.Warnings = append(out.Warnings, parsed.Warnings...)
			out.Truncated = out.Truncated || parsed.Truncated
			out.Evidence = mergeEvidence(out.Evidence, parsed.Evidence...)
		} else {
			if major < 11 {
				return out, errors.New("SQL Server 2008/R2 的 XEL/XEM 读取契约不同，此版不自动读取；请使用 ring_buffer 或导入完整 XDL/XML")
			}
			tree, er := parseTree(raw)
			if er != nil {
				return out, er
			}
			files := descendants(tree, "File")
			if len(files) != 1 {
				return out, errors.New("无法唯一确定当前 system_health XEL 路径")
			}
			sql, er := fileQuery(files[0].attrs["name"], limit)
			if er != nil {
				return out, er
			}
			data, er := query(ctx, m, t, sql)
			if er != nil {
				return out, er
			}
			out.Warnings = append(out.Warnings, "只读取当前 system_health XEL 文件，不扫描已滚动文件；文件读取可能产生额外 I/O。")
			if len(data) > limit {
				out.Truncated = true
				data = data[:limit]
			}
			for _, event := range data {
				if options.RawOnly {
					out.Evidence = mergeEvidence(out.Evidence, capture(field(event, "event_xml"), "system_health / 当前 XEL 原始事件文本", nil))
					continue
				}
				parsed, er := parseCompatible(field(event, "event_xml"), "system_health / 当前 XEL", options.LegacyXML)
				if er != nil {
					return out, er
				}
				out.Graphs = append(out.Graphs, parsed.Graphs...)
				out.Warnings = append(out.Warnings, parsed.Warnings...)
				out.Evidence = mergeEvidence(out.Evidence, parsed.Evidence...)
			}
		}
	}
	if !found {
		return out, fmt.Errorf("system_health 没有可见的 %s 目标；不是“没有死锁”的结论", wanted)
	}
	if options.RawOnly {
		out.Warnings = append(out.Warnings, "仅获取原始捕获文本，未解析、未修补；零图形不代表零死锁。文件可能包含敏感 SQL 和账号信息。")
	}
	// Merge target results in timestamp order and retain an explicit bounded window.
	sortGraphs(out.Graphs)
	if len(out.Graphs) > limit {
		out.Graphs = out.Graphs[:limit]
		out.Truncated = true
	}
	if out.Truncated {
		out.Warnings = append(out.Warnings, "仅显示有限窗口内的记录，不能作为完整审计历史")
	}
	if options.ResolveNames && !options.RawOnly && len(out.Graphs) > 0 {
		out.Warnings = append(out.Warnings, e.resolveNames(ctx, m, t, out.Identity, out.Graphs)...)
	}
	return out, nil
}
