package main

import (
	"encoding/xml"
	"strings"
	"testing"
)

func TestLegacyRepairKnownShapes(t *testing.T) {
	for _, kind := range []string{"missing-close", "missing-root", "wrong-close", "raw-ring", "escaped-ring", "CDATA"} {
		t.Run(kind, func(t *testing.T) {
			original := fixture(t)
			if kind == "wrong-close" {
				original = strings.Replace(original, "</victim-list>", "</deadlock>", 1)
			} else {
				original = strings.Replace(original, "</victim-list>", "", 1)
			}
			if kind == "missing-root" || kind == "escaped-ring" {
				original = strings.TrimSuffix(strings.TrimSpace(original), "</deadlock-list>")
				original = strings.TrimPrefix(original, "<deadlock-list><deadlock>")
			}
			if kind == "CDATA" {
				original = strings.Replace(original, "SELECT status FROM", `SELECT N'&lt;process-list&gt;' AS literal FROM`, 1)
				original = strings.Replace(original, "<inputbuf>", `<inputbuf><![CDATA[SELECT '<victim-list><process-list></deadlock>' AS literal;]]>`, 1)
			}
			fragment := original
			if kind == "raw-ring" || kind == "escaped-ring" {
				if kind == "escaped-ring" {
					var escaped strings.Builder
					xml.EscapeText(&escaped, []byte(original))
					original = escaped.String()
				}
				original = `<RingBufferTarget><event name="xml_deadlock_report" timestamp="2026-11-30T10:00:00Z"><data name="xml_report"><value>` + original + `</value></data></event></RingBufferTarget>`
			}
			if _, err := parseCompatible(original, "test", false); err == nil {
				t.Fatal("strict mode must not repair")
			}
			p, err := parseCompatible(original, "test", true)
			if err != nil {
				t.Fatal(err)
			}
			if len(p.Graphs) != 1 || len(p.Evidence) != 1 || !p.Graphs[0].Repaired || p.Graphs[0].EvidenceID != p.Evidence[0].ID || len(p.Graphs[0].Edges) != 4 {
				t.Fatal(p)
			}
			expected := original
			if kind == "escaped-ring" {
				expected = fragment
			}
			evidence := p.Evidence[0]
			if evidence.OriginalXML != expected || evidence.ID != fullHash(expected) || len(evidence.Patches) == 0 {
				t.Fatal("original evidence altered", kind)
			}
			for _, patch := range evidence.Patches {
				if patch.Before != "" && patch.Before != "</deadlock>" {
					t.Fatal("unexpected replacement", patch)
				}
			}
			clean, err := parseDocument(p.Graphs[0].XML, "strict-after-repair")
			if err != nil || len(clean.Graphs[0].Edges) != 4 {
				t.Fatal(clean, err)
			}
			if kind == "CDATA" && !strings.Contains(p.Graphs[0].Processes[0].Input, "<victim-list><process-list></deadlock>") {
				t.Fatal("SQL literal was modified")
			}
			// The same bytes remain unchanged in the caller and evidence on repeat.
			p2, err := parseCompatible(original, "test", true)
			if err != nil || p2.Evidence[0].OriginalXML != evidence.OriginalXML {
				t.Fatal(err)
			}
		})
	}
}
func TestLegacyModeDoesNotGuessOtherCorruption(t *testing.T) {
	valid := fixture(t)
	p, e := parseCompatible(valid, "test", true)
	if e != nil || len(p.Evidence) != 0 || p.Graphs[0].Repaired {
		t.Fatal(p, e)
	}
	for _, bad := range []string{
		strings.Replace(valid, "</process-list>", "", 1),
		strings.Replace(valid, "</resource-list>", "", 1),
		strings.Replace(valid, "</victim-list>", "</unrelated>", 1),
		strings.Replace(valid, "</victim-list>", "", 1) + "<trailing/>",
		`<!DOCTYPE a SYSTEM "file:///unrelated"><victim-list><victimProcess id="a"/><process-list/></deadlock>`,
		`<victim-list><victimProcess id="a"/><process-list/></deadlock>`,
		`<victim-list>unexpected text<process-list/></deadlock>`,
		`<event name="other"><value>` + strings.Replace(valid, "</victim-list>", "", 1) + `</value></event>`,
	} {
		if _, err := parseCompatible(bad, "test", true); err == nil {
			t.Fatal("unknown corruption must not pass")
		}
	}
}
