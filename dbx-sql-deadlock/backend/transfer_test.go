package main

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func collect(t *testing.T, e *Engine, snap, kind, id string) []byte {
	t.Helper()
	out := []byte{}
	total := 1
	hash := ""
	for len(out) < total {
		chunk, err := e.dataChunk(snap, kind, id, len(out))
		if err != nil {
			t.Fatal(err)
		}
		b, err := base64.StdEncoding.DecodeString(chunk.Data)
		if err != nil {
			t.Fatal(err)
		}
		total = chunk.Total
		if hash != "" && hash != chunk.SHA256 {
			t.Fatal("hash changed")
		}
		hash = chunk.SHA256
		wire, _ := json.Marshal(chunk)
		if len(wire) > 100*1024 {
			t.Fatal("large wire frame")
		}
		out = append(out, b...)
	}
	if len(out) != total || fullHash(string(out)) != hash {
		t.Fatal("incomplete data")
	}
	return out
}
func TestLargeEvidenceNeverRequiresOneLargeRPC(t *testing.T) {
	e := &Engine{vault: fakeVault{}}
	raw := strings.Repeat("<capture>中文😀</capture>\n", 220000)
	if len(raw) > maxXML {
		t.Fatal("bad fixture")
	}
	original := capture(raw, "synthetic ring", nil)
	value := Result{Graphs: []Graph{}, Evidence: []Evidence{original}, RawOnly: true}
	old, _ := json.Marshal(value)
	if len(old) <= 6*1024*1024 {
		t.Fatal("must reproduce previous limit")
	}
	reply, err := e.prepareReply(value)
	if err != nil {
		t.Fatal(err)
	}
	meta := reply.(map[string]any)
	wire, _ := json.Marshal(meta)
	if len(wire) > 100000 || meta["paged"] != true {
		t.Fatal("not a small manifest")
	}
	var restored Evidence
	if err = json.Unmarshal(collect(t, e, meta["snapshotId"].(string), "evidence", original.ID), &restored); err != nil {
		t.Fatal(err)
	}
	if restored.OriginalXML != raw || restored.ID != fullHash(raw) {
		t.Fatal("original evidence changed")
	}
	id := meta["snapshotId"].(string)
	if _, err = e.dataChunk(id, "evidence", original.ID, 1); err == nil {
		t.Fatal("invalid offset")
	}
	if _, err = e.dataChunk(id, "evidence", "another", 0); err == nil {
		t.Fatal("cross ID")
	}
	e.releaseSnapshot(id)
	if _, err = e.dataChunk(id, "evidence", original.ID, 0); err == nil {
		t.Fatal("released snapshot readable")
	}
}
func TestGraphSnapshotDetailAndSearch(t *testing.T) {
	raw := strings.Replace(fixture(t), "BEGIN TRAN;", strings.Repeat("SELECT N'分块测试';\n", 40000)+"BEGIN TRAN;", 1)
	parsed, err := parseDocument(raw, "test")
	if err != nil {
		t.Fatal(err)
	}
	e := &Engine{}
	reply, err := e.prepareReply(parsed)
	if err != nil {
		t.Fatal(err)
	}
	meta, ok := reply.(map[string]any)
	if !ok {
		t.Fatal("must be paged")
	}
	id := meta["snapshotId"].(string)
	var g Graph
	json.Unmarshal(collect(t, e, id, "graph", parsed.Graphs[0].ID), &g)
	if g.XML != parsed.Graphs[0].XML || g.Processes[0].Input != parsed.Graphs[0].Processes[0].Input {
		t.Fatal("graph detail lost")
	}
	ids, err := e.searchSnapshot(id, "分块测试")
	if err != nil || len(ids) != 1 {
		t.Fatal(ids, err)
	}
	ids, err = e.searchSnapshot(id, "not-in-the-graph")
	if err != nil || len(ids) != 0 {
		t.Fatal(ids, err)
	}
	e.dataMu.Lock()
	e.snapshots[id].expires = time.Now().Add(-time.Minute)
	e.dataMu.Unlock()
	if _, err = e.dataChunk(id, "graph", g.ID, 0); err == nil {
		t.Fatal("expiry ignored")
	}
}
func TestChunkUploadUnicodeAndFailures(t *testing.T) {
	e := &Engine{}
	raw := strings.Replace(fixture(t), "BEGIN TRAN;", strings.Repeat("-- 测试😀\n", 50000)+"BEGIN TRAN;", 1)
	bytes := []byte(raw)
	begin, err := e.startUpload(len(bytes), fullHash(raw))
	if err != nil {
		t.Fatal(err)
	}
	id := begin["uploadId"].(string)
	if _, err = e.appendUpload(id, base64.StdEncoding.EncodeToString(bytes[:10]), 5); err == nil {
		t.Fatal("wrong offset accepted")
	}
	for offset := 0; offset < len(bytes); offset += chunkBytes {
		end := offset + chunkBytes
		if end > len(bytes) {
			end = len(bytes)
		}
		if _, err = e.appendUpload(id, base64.StdEncoding.EncodeToString(bytes[offset:end]), offset); err != nil {
			t.Fatal(err)
		}
	}
	parsed, err := e.finishUpload(id, false)
	if err != nil || len(parsed.Graphs) != 1 || !strings.Contains(parsed.Graphs[0].Processes[0].Input, "测试😀") {
		t.Fatal(err)
	}
	for _, kind := range []string{"incomplete", "bad-hash", "cancel", "invalid-utf8"} {
		t.Run(kind, func(t *testing.T) {
			b := []byte("<deadlock/>")
			hash := ""
			if kind == "bad-hash" {
				hash = strings.Repeat("0", 64)
			}
			if kind == "invalid-utf8" {
				b = []byte{0xff, 0xff}
			}
			start, err := e.startUpload(len(b), hash)
			if err != nil {
				t.Fatal(err)
			}
			id := start["uploadId"].(string)
			if kind != "incomplete" {
				e.appendUpload(id, base64.StdEncoding.EncodeToString(b), 0)
			}
			if kind == "cancel" {
				e.cancelUpload(id)
			}
			if _, err = e.finishUpload(id, false); err == nil {
				t.Fatal("invalid upload passed")
			}
		})
	}
	if _, err = e.startUpload(maxXML+1, ""); err == nil {
		t.Fatal("input cap ignored")
	}
}
