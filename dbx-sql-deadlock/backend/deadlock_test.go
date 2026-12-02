package main

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func fixture(t *testing.T) string {
	t.Helper()
	b, e := os.ReadFile("testdata/sample.xdl")
	if e != nil {
		t.Fatal(e)
	}
	return string(b)
}
func event(t *testing.T, stamp string) string {
	raw := fixture(t)
	raw = strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(raw, "<deadlock-list>"), "</deadlock-list>\n"))
	return `<event name="xml_deadlock_report" timestamp="` + stamp + `"><data name="xml_report"><value>` + raw + `</value></data></event>`
}
func TestParserShapes(t *testing.T) {
	raw := fixture(t)
	for _, kind := range []string{"xdl", "event", "ring", "escaped", "victim-attribute", "multi-victim", "parallel", "unknown-process", "exchange"} {
		t.Run(kind, func(t *testing.T) {
			input := raw
			switch kind {
			case "event":
				input = event(t, "2026-11-30T01:02:03Z")
			case "ring":
				input = `<RingBufferTarget truncated="1" droppedCount="2">` + event(t, "2026-11-30T01:02:03Z") + `</RingBufferTarget>`
			case "escaped":
				var escaped strings.Builder
				xml.EscapeText(&escaped, []byte(raw))
				input = `<event name="xml_deadlock_report" timestamp="2026-11-30T01:02:03Z"><data name="xml_report"><value>` + escaped.String() + `</value></data></event>`
			case "victim-attribute":
				input = strings.ReplaceAll(input, "<deadlock>", `<deadlock victim="process-a">`)
				input = strings.ReplaceAll(input, `<victim-list><victimProcess id="process-a"/></victim-list>`, "")
			case "multi-victim":
				input = strings.ReplaceAll(input, "</victim-list>", `<victimProcess id="process-b"/></victim-list>`)
			case "parallel":
				input = strings.ReplaceAll(input, `spid="63" ecid="0"`, `spid="57" ecid="1"`)
			case "unknown-process":
				input = strings.Replace(input, `<owner id="process-b"`, `<owner id="unknown-thread"`, 1)
			case "exchange":
				input = strings.ReplaceAll(input, "keylock", "exchangeEvent")
			}
			p, e := parseDocument(input, "test")
			if e != nil {
				t.Fatal(e)
			}
			if len(p.Graphs) != 1 {
				t.Fatal(p)
			}
			g := p.Graphs[0]
			if len(g.Resources) != 2 || len(g.Edges) != 4 || !g.Processes[0].Victim || len(g.Processes[0].Frames) != 1 || !strings.Contains(g.Processes[0].Input, "BEGIN TRAN") {
				t.Fatal(g)
			}
			if kind == "ring" && (!p.Truncated || len(p.Warnings) == 0) {
				t.Fatal(p)
			}
			if kind == "multi-victim" && !g.Processes[1].Victim {
				t.Fatal(g)
			}
			if kind == "unknown-process" && (len(g.Processes) != 3 || len(g.Warnings) == 0) {
				t.Fatal(g)
			}
			if kind == "event" || kind == "ring" || kind == "escaped" {
				if g.Timestamp != "2026-11-30T01:02:03Z" {
					t.Fatal(g.Timestamp)
				}
			}
			round, e := parseDocument("<deadlock-list>"+g.XML+"</deadlock-list>", "roundtrip")
			if e != nil || len(round.Graphs) != 1 || len(round.Graphs[0].Edges) != 4 {
				t.Fatal(round, e)
			}
		})
	}
}
func TestRejectUnsafeOrBrokenXML(t *testing.T) {
	for _, raw := range []string{"", `<!DOCTYPE a SYSTEM "http://example.invalid/test"><deadlock/>`, `<deadlock>&unknown;</deadlock>`, `<deadlock/><deadlock/>`, `<deadlock-list><deadlock></deadlock-list>`, `<html/>`, strings.Repeat(" ", maxXML+1), strings.Repeat("<event>", 65) + strings.Repeat("</event>", 65), strings.Replace(fixture(t), `id="process-b" spid=`, `id="process-a" spid=`, 1)} {
		if _, e := parseDocument(raw, "test"); e == nil {
			t.Fatal("invalid XML accepted")
		}
	}
}
func TestBoundsDedupAndOrdering(t *testing.T) {
	var s strings.Builder
	s.WriteString(`<RingBufferTarget>`)
	for i := 0; i < 205; i++ {
		s.WriteString(event(t, fmt.Sprintf("2026-11-30T%02d:%02d:00Z", i/60, i%60)))
	}
	s.WriteString(`</RingBufferTarget>`)
	p, e := parseDocument(s.String(), "test")
	if e != nil || len(p.Graphs) != 200 || !p.Truncated || p.Graphs[0].Timestamp != "2026-11-30T03:24:00Z" {
		t.Fatal(len(p.Graphs), p.Truncated, e)
	}
	p, e = parseDocument(`<Events>`+event(t, "2026-11-30T01:00:00Z")+event(t, "2026-11-30T01:00:00Z")+`<event name="other"/></Events>`, "test")
	if e != nil || len(p.Graphs) != 1 {
		t.Fatal(p, e)
	}
}
func TestFileQueryRestrictions(t *testing.T) {
	for _, p := range []string{`\\host\share\a.xel`, `https://example.invalid/a.xel`, `C:\logs\*.xel`, `C:\logs\a.xem`, "relative.xel", "/tmp/a.xel\n"} {
		if _, e := fileQuery(p, 50); e == nil {
			t.Fatal(p)
		}
	}
	for _, p := range []string{`C:\logs\system_health_1.xel`, "/var/opt/mssql/log/system_health_1.xel", `C:\logs\it's_health.xel`} {
		q, e := fileQuery(p, 50)
		if e != nil || !strings.Contains(q, "TOP (51)") || !strings.HasPrefix(q, "SELECT ") {
			t.Fatal(q, e)
		}
	}
	for _, n := range []int{0, 201, -1} {
		if _, e := fileQuery("/tmp/a.xel", n); e == nil {
			t.Fatal(n)
		}
	}
}

type fakeVault struct{}

func (fakeVault) supported() bool            { return false }
func (fakeVault) has(string) (bool, error)   { return false, nil }
func (fakeVault) get(string) (string, error) { return "", nil }
func (fakeVault) set(string, string) error   { return fmt.Errorf("unsupported") }
func (fakeVault) delete(string) error        { return fmt.Errorf("unsupported") }
func TestReadFlowAndErrorStates(t *testing.T) {
	for _, kind := range []string{"ring", "file", "legacy", "missing", "denied", "dbx-truncated", "missing-ring", "bad-xml", "legacy-file"} {
		t.Run(kind, func(t *testing.T) {
			calls := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var req struct {
					ID     int    `json:"id"`
					Method string `json:"method"`
					Params struct {
						Arguments struct {
							SQL         string `json:"sql"`
							Database    string `json:"database"`
							Continue    bool   `json:"continue_on_error"`
							Transaction bool   `json:"use_transaction"`
						} `json:"arguments"`
					} `json:"params"`
				}
				json.NewDecoder(r.Body).Decode(&req)
				if r.Header.Get("Authorization") != "Bearer test-token" {
					t.Error("token missing")
				}
				var result any
				switch req.Method {
				case "initialize":
					result = map[string]any{"protocolVersion": "2025-11-25"}
				case "tools/list":
					result = map[string]any{"tools": []any{map[string]string{"name": "dbx_execute_batch"}}}
				case "tools/call":
					calls++
					a := req.Params.Arguments
					if a.Database != "master" || a.Continue || a.Transaction || !strings.HasPrefix(a.SQL, "SELECT ") {
						t.Error("unexpected SQL or flags", a)
					}
					columns := []string{}
					values := [][]any{}
					failed := false
					switch {
					case a.SQL == identitySQL:
						version := "16.0"
						if kind == "legacy" || kind == "legacy-file" {
							version = "10.50.1600.1"
						}
						columns = []string{"server_name", "product_version", "edition", "engine_edition", "login_name", "database_name"}
						values = [][]any{{"MOCK-SQL", version, "Developer", 3, "demo", "master"}}
					case a.SQL == targetsSQL:
						columns = []string{"session_name", "target_name", "target_data"}
						target := `<RingBufferTarget>` + event(t, "2026-11-30T00:00:00Z") + `</RingBufferTarget>`
						if kind == "bad-xml" {
							target = "<RingBufferTarget>broken"
						}
						if kind != "missing" {
							values = append(values, []any{"system_health", "ring_buffer", target})
						}
						if kind == "file" || kind == "missing-ring" || kind == "legacy-file" {
							values = [][]any{{"system_health", "event_file", `<EventFileTarget><File name="C:\logs\system_health_1.xel"/></EventFileTarget>`}}
						}
						failed = kind == "denied"
					case strings.Contains(a.SQL, "sys.fn_xe_file_target_read_file"):
						columns = []string{"event_xml", "file_name", "file_offset"}
						values = [][]any{{event(t, "2026-11-30T00:00:00Z"), `C:\logs\system_health_1.xel`, 1024}}
					default:
						t.Error("non-internal SQL", a.SQL)
					}
					item := map[string]any{"columns": columns, "rows": values}
					if len(values) > 0 {
						item["error_message"] = values[0][0]
					}
					if failed {
						item["execution_error"] = true
						item["error_message"] = "permission denied"
					}
					if kind == "dbx-truncated" {
						item["truncated"] = true
					}
					result = map[string]any{"isError": false, "structuredContent": map[string]any{"results": []any{item}}}
				}
				json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
			}))
			defer server.Close()
			e := &Engine{vault: fakeVault{}}
			source := "ring"
			if kind == "file" || kind == "legacy-file" {
				source = "file"
			}
			result, err := e.read(context.Background(), Target{Endpoint: server.URL, ConnectionID: "mock"}, "test-token", source, 50)
			success := kind == "ring" || kind == "file" || kind == "legacy"
			if success {
				if err != nil || len(result.Graphs) != 1 {
					t.Fatal(result, err)
				}
			} else if err == nil {
				t.Fatal("failure must not become an empty success")
			}
			if calls < 1 || calls > 3 {
				t.Fatal(calls)
			}
		})
	}
}

type memoryVault map[string]string

func (v memoryVault) supported() bool              { return true }
func (v memoryVault) has(s string) (bool, error)   { _, ok := v[s]; return ok, nil }
func (v memoryVault) get(s string) (string, error) { return v[s], nil }
func (v memoryVault) set(s, token string) error    { v[s] = token; return nil }
func (v memoryVault) delete(s string) error        { delete(v, s); return nil }
func TestTokenRememberAndScope(t *testing.T) {
	t.Setenv("DBX_DEADLOCK_MCP_TOKEN", "")
	e := &Engine{vault: memoryVault{}}
	resolve := func(address, manual string) (string, error) {
		endpoint, err := parseEndpoint(address)
		if err != nil {
			return "", err
		}
		return e.resolveToken(endpoint, manual)
	}
	status, err := e.credential("deadlock/token/save", "http://localhost:5225/mcp", "synthetic-token")
	if err != nil || !status.Saved {
		t.Fatal(status, err)
	}
	token, err := resolve("http://127.0.0.1:5225/mcp", "")
	if err != nil || token != "synthetic-token" {
		t.Fatal("restore failed", err)
	}
	token, err = resolve("http://127.0.0.1:5226/mcp", "")
	if err != nil || token != "" {
		t.Fatal("cross endpoint", err)
	}
	status, err = e.credential("deadlock/token/status", "http://localhost:5225/mcp", "")
	if err != nil || !status.Saved {
		t.Fatal(status, err)
	}
	data, _ := json.Marshal(status)
	if strings.Contains(string(data), "synthetic-token") {
		t.Fatal("secret exposed")
	}
	t.Setenv("DBX_DEADLOCK_MCP_TOKEN", "environment-token")
	token, err = resolve("http://localhost:5225/mcp", "")
	if err != nil || token != "environment-token" {
		t.Fatal("priority", err)
	}
	token, err = resolve("http://localhost:5225/mcp", "manual-token")
	if err != nil || token != "manual-token" {
		t.Fatal("manual", err)
	}
	t.Setenv("DBX_DEADLOCK_MCP_TOKEN", "")
	if _, err = e.credential("deadlock/token/delete", "http://localhost:5225/mcp", ""); err != nil {
		t.Fatal(err)
	}
	token, err = resolve("http://localhost:5225/mcp", "")
	if err != nil || token != "" {
		t.Fatal("delete", err)
	}
	for _, bad := range []string{"", "a\nb", "a\x00b", strings.Repeat("a", 8193)} {
		if _, err = e.credential("deadlock/token/save", "http://localhost:5225/mcp", bad); err == nil {
			t.Fatal("invalid token")
		}
	}
}

func TestTranscodedUTF16Declaration(t *testing.T) {
	p, e := parseDocument(`<?xml version="1.0" encoding="utf-16"?>`+fixture(t), "test")
	if e != nil || len(p.Graphs) != 1 {
		t.Fatal(p, e)
	}
}

func TestCompositeResourcesNotFlattened(t *testing.T) {
	raw := strings.Replace(fixture(t), `<owner-list><owner id="process-b" mode="X"/></owner-list>`, `<nested><owner-list><owner id="process-b" mode="X"/></owner-list></nested>`, 1)
	p, e := parseDocument(raw, "test")
	if e != nil || len(p.Graphs[0].Edges) != 3 || len(p.Graphs[0].Warnings) == 0 {
		t.Fatal(p, e)
	}
}
