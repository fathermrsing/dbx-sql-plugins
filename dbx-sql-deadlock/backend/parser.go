package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
)

const maxXML = 8 * 1024 * 1024
const maxGraphs = 200

type node struct {
	name       string
	attrs      map[string]string
	text       string
	textParts  []string
	children   []*node
	start, end int64
}
type Process struct {
	WaitResolved *NameResolution   `json:"waitResolved,omitempty"`
	ID           string            `json:"id"`
	Victim       bool              `json:"victim"`
	Attrs        map[string]string `json:"attrs"`
	Input        string            `json:"input"`
	Frames       []Frame           `json:"frames"`
}
type Frame struct {
	Attrs map[string]string `json:"attrs"`
	SQL   string            `json:"sql"`
}
type Resource struct {
	Resolved *NameResolution   `json:"resolved,omitempty"`
	ID       string            `json:"id"`
	Kind     string            `json:"kind"`
	Attrs    map[string]string `json:"attrs"`
}
type Edge struct {
	Process  string `json:"process"`
	Resource string `json:"resource"`
	Kind     string `json:"kind"`
	Mode     string `json:"mode"`
	Request  string `json:"request"`
}
type Graph struct {
	CatalogNote string     `json:"catalogNote,omitempty"`
	Repaired    bool       `json:"repaired"`
	EvidenceID  string     `json:"evidenceId,omitempty"`
	ID          string     `json:"id"`
	Timestamp   string     `json:"timestamp"`
	Source      string     `json:"source"`
	Processes   []Process  `json:"processes"`
	Resources   []Resource `json:"resources"`
	Edges       []Edge     `json:"edges"`
	Warnings    []string   `json:"warnings"`
	XML         string     `json:"xml"`
}
type Parsed struct {
	Evidence  []Evidence `json:"evidence"`
	Graphs    []Graph    `json:"graphs"`
	Warnings  []string   `json:"warnings"`
	Truncated bool       `json:"truncated"`
}

func parseTree(raw string) (*node, error) {
	if len(raw) > maxXML {
		return nil, errors.New("XML 超过 8 MiB，拒绝解析")
	}
	raw = strings.TrimPrefix(raw, "\ufeff")
	d := xml.NewDecoder(strings.NewReader(raw))
	// The RPC carries Unicode as UTF-8 even when the original XDL declaration
	// says UTF-16; the browser decodes the original file before sending JSON.
	d.CharsetReader = unicodeCharset
	var stack []*node
	var root *node
	count := 0
	for {
		offset := d.InputOffset()
		t, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("XML 解析失败：%v；可显式勾选旧版 XML 兼容模式，仅处理已知结构缺陷", err)
		}
		switch v := t.(type) {
		case xml.Directive:
			return nil, errors.New("不接受 DTD/DOCTYPE 等 XML 指令")
		case xml.StartElement:
			count++
			if count > 50000 || len(stack) >= 64 {
				return nil, errors.New("XML 节点数或嵌套深度超过限制")
			}
			n := &node{name: v.Name.Local, attrs: map[string]string{}, start: offset}
			for _, a := range v.Attr {
				if _, ok := n.attrs[a.Name.Local]; ok {
					return nil, errors.New("XML 属性重名")
				}
				n.attrs[a.Name.Local] = a.Value
			}
			if len(stack) == 0 {
				if root != nil {
					return nil, errors.New("XML 包含多个根节点")
				}
				root = n
			} else {
				p := stack[len(stack)-1]
				p.children = append(p.children, n)
			}
			stack = append(stack, n)
		case xml.EndElement:
			n := stack[len(stack)-1]
			n.text = strings.Join(n.textParts, "")
			n.textParts = nil
			n.end = d.InputOffset()
			stack = stack[:len(stack)-1]
		case xml.CharData:
			if len(stack) > 0 {
				n := stack[len(stack)-1]
				n.textParts = append(n.textParts, string(v))
			} else if strings.TrimSpace(string(v)) != "" {
				return nil, errors.New("XML 根节点之外存在文本")
			}
		}
	}
	if root == nil || len(stack) != 0 {
		return nil, errors.New("XML 为空或不完整")
	}
	return root, nil
}
func children(n *node, name string) []*node {
	var out []*node
	for _, c := range n.children {
		if c.name == name {
			out = append(out, c)
		}
	}
	return out
}
func descendants(n *node, name string) []*node {
	var out []*node
	for _, c := range n.children {
		if c.name == name {
			out = append(out, c)
		}
		out = append(out, descendants(c, name)...)
	}
	return out
}
func content(n *node) string {
	s := n.text
	for _, c := range n.children {
		s += content(c)
	}
	return strings.TrimSpace(s)
}

func parseDocument(raw, source string) (Parsed, error) {
	return parseDocumentDepth(strings.TrimPrefix(raw, "\ufeff"), source, 0)
}
func parseDocumentDepth(raw, source string, depth int) (Parsed, error) {
	return parseDocumentDepthMode(raw, source, depth, false)
}
func parseDocumentDepthMode(raw, source string, depth int, compatible bool) (Parsed, error) {
	out := Parsed{Graphs: []Graph{}, Warnings: []string{}, Evidence: []Evidence{}}
	root, err := parseTree(raw)
	repairID := ""
	if err != nil {
		if !compatible {
			return out, err
		}
		fixed, patches, repairErr := repairLegacyXML(raw)
		if repairErr != nil {
			return out, fmt.Errorf("%v；兼容修补未应用：%v。可用“读取原始 XML”保留捕获文本", err, repairErr)
		}
		evidence := capture(raw, source, patches)
		repairID = evidence.ID
		out.Evidence = append(out.Evidence, evidence)
		raw = fixed
		root, err = parseTree(raw)
		if err != nil {
			return out, err
		}
		out.Warnings = append(out.Warnings, "已按 KB978629 生成兼容副本，图形不是原始 XML 的直接解析；原文及修补记录已保留，可分别导出")
	}
	switch root.name {
	case "deadlock", "deadlock-list", "event", "RingBufferTarget", "Events":
	default:
		return out, errors.New("不支持的 XML 根节点；请导入 deadlock / deadlock-list / Extended Events XML")
	}
	if root.name == "RingBufferTarget" {
		out.Truncated = root.attrs["truncated"] == "1"
		if out.Truncated {
			out.Warnings = append(out.Warnings, "ring_buffer XML 已截断，部分历史记录可能不可见")
		}
		if n := root.attrs["droppedCount"]; n != "" && n != "0" {
			out.Warnings = append(out.Warnings, "ring_buffer 报告丢弃事件数："+n)
		}
	}
	if root.name == "RingBufferTarget" || root.name == "Events" {
		sort.SliceStable(root.children, func(i, j int) bool { return root.children[i].attrs["timestamp"] > root.children[j].attrs["timestamp"] })
	}
	var visit func(*node, string) error
	visit = func(n *node, timestamp string) error {
		if n.name == "event" {
			if n.attrs["name"] != "xml_deadlock_report" {
				return nil
			}
			timestamp = n.attrs["timestamp"]
		}
		if n.name == "deadlock" {
			if len(out.Graphs) >= maxGraphs {
				out.Truncated = true
				return nil
			}
			g, err := makeGraph(n, raw, timestamp, source)
			if err != nil {
				return err
			}
			if repairID != "" {
				g.Repaired = true
				g.EvidenceID = repairID
				g.Warnings = append(g.Warnings, "已修补旧版结构标签；请与原始捕获文本及补丁记录交叉核验")
			}
			out.Graphs = append(out.Graphs, g)
			return nil
		}
		// SQL Server 2008 reports can store an escaped XML string in <value>.
		if n.name == "value" && len(n.children) == 0 && (strings.Contains(n.text, "<deadlock") || strings.Contains(n.text, "<victim-list")) {
			if depth >= 2 {
				return errors.New("XML 字符串嵌套超过限制")
			}
			parsed, err := parseDocumentDepthMode(n.text, source+" / 解码后的 value", depth+1, compatible)
			if err != nil {
				return err
			}
			for _, g := range parsed.Graphs {
				if len(out.Graphs) >= maxGraphs {
					out.Truncated = true
					break
				}
				if g.Timestamp == "" {
					g.Timestamp = timestamp
					g.ID = graphID(g.XML, timestamp)
				}
				out.Graphs = append(out.Graphs, g)
			}
			out.Warnings = append(out.Warnings, parsed.Warnings...)
			out.Evidence = mergeEvidence(out.Evidence, parsed.Evidence...)
			out.Truncated = out.Truncated || parsed.Truncated
		}
		for _, c := range n.children {
			if err := visit(c, timestamp); err != nil {
				return err
			}
		}
		return nil
	}
	if err = visit(root, ""); err != nil {
		return out, err
	}
	if repairID != "" && len(out.Graphs) == 0 {
		return out, errors.New("兼容副本中没有可确认的死锁图；不显示推测结果")
	}
	if out.Truncated {
		out.Warnings = append(out.Warnings, "显示结果可能不完整；每次最多解析 200 个死锁")
	}
	sort.SliceStable(out.Graphs, func(i, j int) bool { return out.Graphs[i].Timestamp > out.Graphs[j].Timestamp })
	seen := map[string]bool{}
	unique := []Graph{}
	for _, g := range out.Graphs {
		if !seen[g.ID] {
			seen[g.ID] = true
			unique = append(unique, g)
		}
	}
	out.Graphs = unique
	return out, nil
}
func graphID(raw, timestamp string) string {
	s := sha256.Sum256([]byte(timestamp + "\n" + raw))
	return hex.EncodeToString(s[:])[:20]
}
func makeGraph(n *node, raw, timestamp, source string) (Graph, error) {
	g := Graph{Timestamp: timestamp, Source: source, Processes: []Process{}, Resources: []Resource{}, Edges: []Edge{}, Warnings: []string{}, XML: raw[n.start:n.end]}
	g.ID = graphID(g.XML, timestamp)
	victims := map[string]bool{}
	if n.attrs["victim"] != "" {
		victims[n.attrs["victim"]] = true
	}
	for _, v := range descendants(n, "victimProcess") {
		victims[v.attrs["id"]] = true
	}
	ids := map[string]bool{}
	for _, list := range children(n, "process-list") {
		for _, p := range children(list, "process") {
			id := p.attrs["id"]
			if id == "" || ids[id] {
				return g, errors.New("死锁图的进程 ID 缺失或重复")
			}
			ids[id] = true
			process := Process{ID: id, Victim: victims[id], Attrs: p.attrs, Frames: []Frame{}}
			for _, b := range children(p, "inputbuf") {
				process.Input = content(b)
			}
			for _, f := range descendants(p, "frame") {
				process.Frames = append(process.Frames, Frame{Attrs: f.attrs, SQL: content(f)})
			}
			g.Processes = append(g.Processes, process)
		}
	}
	for _, list := range children(n, "resource-list") {
		for _, r := range list.children {
			id := fmt.Sprintf("resource-%d", len(g.Resources)+1)
			g.Resources = append(g.Resources, Resource{ID: id, Kind: r.name, Attrs: r.attrs})
			for _, kind := range []string{"owner", "waiter"} {
				var direct []*node
				for _, list := range children(r, kind+"-list") {
					direct = append(direct, children(list, kind)...)
				}
				if len(descendants(r, kind)) > len(direct) {
					g.Warnings = append(g.Warnings, "资源 "+id+" 包含复合/嵌套锁关系；图中只绘制明确的外层关系，完整结构请查看 XML")
				}
				for _, item := range direct {
					pid := item.attrs["id"]
					if pid == "" {
						g.Warnings = append(g.Warnings, "资源 "+id+" 的 "+kind+" 缺少进程 ID")
						continue
					}
					if !ids[pid] {
						ids[pid] = true
						g.Processes = append(g.Processes, Process{ID: pid, Victim: victims[pid], Attrs: map[string]string{}, Frames: []Frame{}})
						g.Warnings = append(g.Warnings, "资源引用了未包含详情的进程："+pid)
					}
					g.Edges = append(g.Edges, Edge{Process: pid, Resource: id, Kind: kind, Mode: item.attrs["mode"], Request: item.attrs["requestType"]})
				}
			}
		}
	}
	if len(g.Processes) == 0 {
		return g, errors.New("deadlock 中没有进程记录")
	}
	if len(g.Resources) == 0 {
		g.Warnings = append(g.Warnings, "XML 没有资源记录，不能还原完整等待关系")
	}
	for id := range victims {
		if !ids[id] {
			g.Warnings = append(g.Warnings, "牺牲者未包含在进程列表："+id)
		}
	}
	return g, nil
}
