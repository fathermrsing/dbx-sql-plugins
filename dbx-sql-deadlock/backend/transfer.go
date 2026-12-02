package main

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

const chunkBytes = 64 * 1024
const snapshotBudget = 64 * 1024 * 1024
const inlineBudget = 1024 * 1024

type snapshot struct {
	items   map[string][]byte
	hashes  map[string]string
	size    int
	expires time.Time
}
type upload struct {
	data    []byte
	total   int
	hash    string
	expires time.Time
}
type Chunk struct {
	SnapshotID string `json:"snapshotId"`
	Kind       string `json:"kind"`
	ID         string `json:"id"`
	Offset     int    `json:"offset"`
	Total      int    `json:"total"`
	SHA256     string `json:"sha256"`
	Data       string `json:"data"`
}

func compactJSON(v any) ([]byte, error) {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	if err := e.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(b.Bytes(), []byte("\n")), nil
}
func randomID() (string, error) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}
func (e *Engine) pruneTransfers() {
	now := time.Now()
	for id, s := range e.snapshots {
		if now.After(s.expires) {
			delete(e.snapshots, id)
		}
	}
	for id, u := range e.uploads {
		if now.After(u.expires) {
			delete(e.uploads, id)
		}
	}
}
func shorten(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}
func graphSummary(g Graph) map[string]any {
	processes := []Process{}
	for i, p := range g.Processes {
		if i >= 20 {
			break
		}
		a := map[string]string{}
		for _, key := range []string{"spid", "ecid", "loginname", "hostname"} {
			a[key] = shorten(p.Attrs[key], 80)
		}
		processes = append(processes, Process{ID: p.ID, Victim: p.Victim, Attrs: a, Frames: []Frame{}})
	}
	resources := []Resource{}
	for i, r := range g.Resources {
		if i >= 8 {
			break
		}
		resources = append(resources, Resource{ID: r.ID, Kind: r.Kind, Attrs: map[string]string{"objectname": shorten(r.Attrs["objectname"], 100)}})
	}
	return map[string]any{"id": g.ID, "timestamp": g.Timestamp, "source": g.Source, "repaired": g.Repaired, "evidenceId": g.EvidenceID, "processes": processes, "resources": resources, "edges": []Edge{}, "warnings": []string{}, "lazy": true, "processCount": len(g.Processes), "resourceCount": len(g.Resources), "edgeCount": len(g.Edges)}
}

// Large responses become immutable memory snapshots, not truncated JSON.
// Summary metadata is sent first; graph/evidence bodies are requested by ID.
func (e *Engine) prepareReply(value any) (any, error) {
	encoded, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	if len(encoded) <= inlineBudget {
		return value, nil
	}
	var graphs []Graph
	var evidence []Evidence
	var warnings []string
	var truncated, rawOnly bool
	var identity Row
	var source string
	switch v := value.(type) {
	case Parsed:
		graphs, evidence, warnings, truncated = v.Graphs, v.Evidence, v.Warnings, v.Truncated
	case Result:
		graphs, evidence, warnings, truncated, rawOnly, identity, source = v.Graphs, v.Evidence, v.Warnings, v.Truncated, v.RawOnly, v.Identity, v.Source
	default:
		return nil, errors.New("非数据响应异常超限")
	}
	items := map[string][]byte{}
	list := []map[string]any{}
	captures := []map[string]any{}
	size := 0
	for _, g := range graphs {
		data, err := compactJSON(g)
		if err != nil {
			return nil, err
		}
		key := "graph/" + g.ID
		if _, ok := items[key]; !ok {
			size += len(data)
			items[key] = data
		}
		list = append(list, graphSummary(g))
	}
	for _, v := range evidence {
		data, err := compactJSON(v)
		if err != nil {
			return nil, err
		}
		key := "evidence/" + v.ID
		if _, ok := items[key]; !ok {
			size += len(data)
			items[key] = data
		}
		captures = append(captures, map[string]any{"id": v.ID, "source": v.Source, "lazy": true, "originalBytes": len(v.OriginalXML), "patchCount": len(v.Patches)})
	}
	if size > snapshotBudget {
		return nil, errors.New("完整数据超过 64 MiB 内存快照上限；未截断，请缩小采集窗口或分开导入")
	}
	id, err := randomID()
	if err != nil {
		return nil, err
	}
	response := map[string]any{"paged": true, "snapshotId": id, "graphs": list, "evidence": captures, "warnings": append(append([]string{}, warnings...), "数据较大：列表先显示摘要，图形和原始证据按需分块加载；未截断 XML。快照在内存保留30分钟。"), "identity": identity, "source": source, "rawOnly": rawOnly, "truncated": truncated}
	meta, err := json.Marshal(response)
	if err != nil || len(meta) > inlineBudget {
		return nil, errors.New("摘要元数据超过 1 MiB；未截断，请缩小窗口")
	}
	e.dataMu.Lock()
	defer e.dataMu.Unlock()
	e.pruneTransfers()
	if e.snapshots == nil {
		e.snapshots = map[string]*snapshot{}
	}
	used := 0
	for _, s := range e.snapshots {
		used += s.size
	}
	if used+size > snapshotBudget || len(e.snapshots) >= 8 {
		return nil, errors.New("内存快照额度已满；请清除旧结果后重新读取，或等待快照过期")
	}
	hashes := map[string]string{}
	for key, data := range items {
		hashes[key] = fullHash(string(data))
	}
	e.snapshots[id] = &snapshot{items: items, hashes: hashes, size: size, expires: time.Now().Add(30 * time.Minute)}
	return response, nil
}
func (e *Engine) dataChunk(snapshotID, kind, id string, offset int) (Chunk, error) {
	e.dataMu.Lock()
	defer e.dataMu.Unlock()
	e.pruneTransfers()
	s := e.snapshots[snapshotID]
	if s == nil {
		return Chunk{}, errors.New("内存快照不存在或已过期，请重新读取/导入")
	}
	if kind != "graph" && kind != "evidence" {
		return Chunk{}, errors.New("未知数据种类")
	}
	data, ok := s.items[kind+"/"+id]
	if !ok {
		return Chunk{}, errors.New("该 ID 不属于此快照")
	}
	if offset < 0 || offset > len(data) || offset%chunkBytes != 0 {
		return Chunk{}, errors.New("分块偏移无效")
	}
	end := offset + chunkBytes
	if end > len(data) {
		end = len(data)
	}
	return Chunk{SnapshotID: snapshotID, Kind: kind, ID: id, Offset: offset, Total: len(data), SHA256: s.hashes[kind+"/"+id], Data: base64.StdEncoding.EncodeToString(data[offset:end])}, nil
}
func (e *Engine) releaseSnapshot(id string) {
	e.dataMu.Lock()
	defer e.dataMu.Unlock()
	delete(e.snapshots, id)
}
func (e *Engine) searchSnapshot(id, q string) ([]string, error) {
	if len([]rune(q)) > 256 {
		return nil, errors.New("搜索文本最多256字符")
	}
	q = strings.ToLower(q)
	e.dataMu.Lock()
	defer e.dataMu.Unlock()
	e.pruneTransfers()
	s := e.snapshots[id]
	if s == nil {
		return nil, errors.New("快照已过期，请重新读取")
	}
	out := []string{}
	for key, data := range s.items {
		if strings.HasPrefix(key, "graph/") && strings.Contains(strings.ToLower(string(data)), q) {
			out = append(out, strings.TrimPrefix(key, "graph/"))
		}
	}
	return out, nil
}
func (e *Engine) startUpload(total int, hash string) (map[string]any, error) {
	if total < 1 || total > maxXML {
		return nil, errors.New("解码后的 XML 文本限制 8 MiB")
	}
	if hash != "" {
		b, err := hex.DecodeString(hash)
		if err != nil || len(b) != 32 {
			return nil, errors.New("SHA-256 无效")
		}
	}
	id, err := randomID()
	if err != nil {
		return nil, err
	}
	e.dataMu.Lock()
	defer e.dataMu.Unlock()
	e.pruneTransfers()
	if len(e.uploads) >= 2 {
		return nil, errors.New("已有导入进行中，请完成或取消后重试")
	}
	if e.uploads == nil {
		e.uploads = map[string]*upload{}
	}
	e.uploads[id] = &upload{total: total, hash: strings.ToLower(hash), expires: time.Now().Add(5 * time.Minute)}
	return map[string]any{"uploadId": id, "chunkBytes": chunkBytes}, nil
}
func (e *Engine) appendUpload(id, data string, offset int) (map[string]int, error) {
	if len(data) > base64.StdEncoding.EncodedLen(chunkBytes) {
		return nil, errors.New("上传分块超过 64 KiB")
	}
	b, err := base64.StdEncoding.DecodeString(data)
	if err != nil || len(b) == 0 {
		return nil, errors.New("上传分块无效")
	}
	e.dataMu.Lock()
	defer e.dataMu.Unlock()
	e.pruneTransfers()
	u := e.uploads[id]
	if u == nil {
		return nil, errors.New("导入已取消或过期")
	}
	if offset != len(u.data) || len(u.data)+len(b) > u.total {
		return nil, errors.New("上传顺序/长度不匹配，不接受缺失或重复分块")
	}
	u.data = append(u.data, b...)
	return map[string]int{"received": len(u.data), "total": u.total}, nil
}
func (e *Engine) finishUpload(id string, legacy bool) (Parsed, error) {
	e.dataMu.Lock()
	e.pruneTransfers()
	u := e.uploads[id]
	delete(e.uploads, id)
	e.dataMu.Unlock()
	if u == nil {
		return Parsed{}, errors.New("导入已取消或过期")
	}
	if len(u.data) != u.total {
		return Parsed{}, errors.New("XML 尚未完整上传，未尝试解析")
	}
	if !utf8.Valid(u.data) {
		return Parsed{}, errors.New("分块上传必须是 UTF-8 解码文本")
	}
	raw := string(u.data)
	if u.hash != "" && fullHash(raw) != u.hash {
		return Parsed{}, fmt.Errorf("上传完整性校验失败，未尝试解析")
	}
	return parseCompatible(raw, "本地分块导入", legacy)
}
func (e *Engine) cancelUpload(id string) {
	e.dataMu.Lock()
	defer e.dataMu.Unlock()
	delete(e.uploads, id)
}
