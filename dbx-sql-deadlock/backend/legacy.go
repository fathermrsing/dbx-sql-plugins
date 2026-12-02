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

func fullHash(raw string) string { h := sha256.Sum256([]byte(raw)); return hex.EncodeToString(h[:]) }
func unicodeCharset(label string, input io.Reader) (io.Reader, error) {
	switch strings.ToLower(label) {
	case "utf-8", "utf-16", "utf-16le", "utf-16be":
		return input, nil
	default:
		return nil, errors.New("只支持 UTF-8 / UTF-16 XML；请先转换文件编码")
	}
}
func mergeEvidence(dst []Evidence, src ...Evidence) []Evidence {
	seen := map[string]bool{}
	for _, e := range dst {
		seen[e.ID] = true
	}
	for _, e := range src {
		if !seen[e.ID] {
			dst = append(dst, e)
			seen[e.ID] = true
		}
	}
	return dst
}

// A patch changes structural tags only. Offsets refer to the UTF-8 decoded
// input string, not original file bytes or UTF-16 code units.
type XMLPatch struct {
	Offset int64  `json:"offset"`
	Before string `json:"before"`
	After  string `json:"after"`
	Reason string `json:"reason"`
}
type Evidence struct {
	ID          string     `json:"id"`
	Source      string     `json:"source"`
	OriginalXML string     `json:"originalXml"`
	Patches     []XMLPatch `json:"patches"`
}

func capture(raw, source string, patches []XMLPatch) Evidence {
	return Evidence{ID: fullHash(raw), Source: source, OriginalXML: raw, Patches: patches}
}

// Recognizes only KB978629's missing deadlock opening tag and victim-list
// closing tag. RawToken understands comments/CDATA/attribute quoting; no global
// replacement is ever applied to SQL text, attributes or escaped payloads.
func repairLegacyXML(raw string) (string, []XMLPatch, error) {
	if len(raw) > maxXML {
		return "", nil, errors.New("XML 超过大小限制")
	}
	d := xml.NewDecoder(strings.NewReader(raw))
	d.CharsetReader = unicodeCharset
	type token struct {
		value      xml.Token
		start, end int64
	}
	tokens := []token{}
	for {
		start := d.InputOffset()
		v, err := d.RawToken()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", nil, err
		}
		if _, ok := v.(xml.Directive); ok {
			return "", nil, errors.New("禁止修补包含 DTD/DOCTYPE 的文档")
		}
		tokens = append(tokens, token{xml.CopyToken(v), start, d.InputOffset()})
		if len(tokens) > 150000 {
			return "", nil, errors.New("XML token 数超过限制")
		}
	}
	stack := []string{}
	patches := []XMLPatch{}
	count := 0
	eventDepth := -1
	deadlockEvent := false
	top := func() string {
		if len(stack) == 0 {
			return ""
		}
		return stack[len(stack)-1]
	}
	nextIsProcessList := func(i int) bool {
		for j := i + 1; j < len(tokens); j++ {
			switch v := tokens[j].value.(type) {
			case xml.CharData:
				if strings.TrimSpace(string(v)) != "" {
					return false
				}
			case xml.Comment:
				continue
			case xml.StartElement:
				return v.Name.Space == "" && v.Name.Local == "process-list"
			default:
				return false
			}
		}
		return false
	}
	for i, t := range tokens {
		switch v := t.value.(type) {
		case xml.StartElement:
			count++
			if count > 50000 || len(stack) >= 64 {
				return "", nil, errors.New("XML 节点数或深度超限")
			}
			if v.Name.Space != "" {
				return "", nil, errors.New("带命名空间的异常 XML 不在兼容修补范围")
			}
			name := v.Name.Local
			if name == "event" {
				if eventDepth >= 0 {
					return "", nil, errors.New("嵌套 event 不属于已知缺陷")
				}
				eventDepth = len(stack)
				for _, a := range v.Attr {
					if a.Name.Local == "name" && a.Value == "xml_deadlock_report" {
						deadlockEvent = true
					}
				}
			}
			if name == "victim-list" && eventDepth >= 0 && !deadlockEvent {
				return "", nil, errors.New("不会修补非 xml_deadlock_report 事件")
			}
			if name == "victim-list" && (top() == "" || top() == "deadlock-list" || top() == "value") {
				patches = append(patches, XMLPatch{t.start, "", "<deadlock>", "KB978629：补齐缺失的 deadlock 开始标签"})
				stack = append(stack, "deadlock")
			}
			if name == "process-list" && top() == "victim-list" && len(stack) >= 2 && stack[len(stack)-2] == "deadlock" {
				patches = append(patches, XMLPatch{t.start, "", "</victim-list>", "KB978629：在 process-list 前补齐 victim-list 结束标签"})
				stack = stack[:len(stack)-1]
			}
			// Do not infer unrelated or malformed nesting from arbitrary documents.
			if name == "victim-list" && top() != "deadlock" {
				return "", nil, errors.New("victim-list 所在位置不符合已知缺陷")
			}
			if top() == "victim-list" && name != "victimProcess" {
				return "", nil, errors.New("victim-list 内存在未知结构，拒绝猜测修补")
			}
			stack = append(stack, name)
		case xml.EndElement:
			name := v.Name.Local
			if name == "deadlock" && top() == "victim-list" && len(stack) >= 2 && stack[len(stack)-2] == "deadlock" && nextIsProcessList(i) {
				patches = append(patches, XMLPatch{t.start, raw[t.start:t.end], "</victim-list>", "旧版错误结束标签：仅在紧邻 process-list 的明确位置替换"})
				stack = stack[:len(stack)-1]
				continue
			}
			if v.Name.Space != "" || top() != name {
				return "", nil, fmt.Errorf("发现非已知模式的标签不配对：%s / %s", top(), name)
			}
			stack = stack[:len(stack)-1]
			if name == "event" && len(stack) == eventDepth {
				eventDepth = -1
				deadlockEvent = false
			}
		case xml.CharData:
			if top() == "victim-list" && strings.TrimSpace(string(v)) != "" {
				return "", nil, errors.New("victim-list 含未知文本，拒绝猜测修补")
			}
		}
	}
	if len(stack) != 0 || len(patches) == 0 {
		return "", nil, errors.New("不符合已知 victim-list/deadlock 缺陷；不修补其他截断或损坏")
	}
	// Stable descending offsets preserve multiple insertions at the same offset.
	sort.SliceStable(patches, func(i, j int) bool { return patches[i].Offset < patches[j].Offset })
	var fixed strings.Builder
	var last int64
	for _, p := range patches {
		if p.Offset < last {
			return "", nil, errors.New("修补位置重叠")
		}
		fixed.WriteString(raw[last:p.Offset])
		fixed.WriteString(p.After)
		last = p.Offset + int64(len(p.Before))
	}
	fixed.WriteString(raw[last:])
	result := fixed.String()
	// This must become a complete strict document, never permissive XML.
	tree, err := parseTree(result)
	if err != nil {
		return "", nil, err
	}
	graphs := descendants(tree, "deadlock")
	if tree.name == "deadlock" {
		graphs = append([]*node{tree}, graphs...)
	}
	if len(graphs) == 0 {
		return "", nil, errors.New("修补后没有完整 deadlock")
	}
	for _, g := range graphs {
		vs, ps, rs := children(g, "victim-list"), children(g, "process-list"), children(g, "resource-list")
		if len(vs) != 1 || len(ps) != 1 || len(rs) != 1 || len(children(vs[0], "victimProcess")) == 0 || len(children(ps[0], "process")) == 0 || len(rs[0].children) == 0 {
			return "", nil, errors.New("修补后缺少完整的 victim/process/resource 结构，拒绝显示推测图")
		}
	}
	return result, patches, nil
}

func parseCompatible(raw, source string, enabled bool) (Parsed, error) {
	return parseDocumentDepthMode(strings.TrimPrefix(raw, "\ufeff"), source, 0, enabled)
}
