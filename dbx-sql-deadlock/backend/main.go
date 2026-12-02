package main

import (
	"context"
	"encoding/json"
	"fmt"
	sdk "github.com/t8y2/dbx/plugins/sdk/go/dbx-plugin-sdk"
	"os"
	"sort"
	"time"
)

const pluginID = "io.github.fathermrsing.sql-deadlock"

func sortGraphs(graphs []Graph) {
	sort.SliceStable(graphs, func(i, j int) bool { return graphs[i].Timestamp > graphs[j].Timestamp })
}
func main() {
	e := &Engine{vault: newTokenVault()}
	handler := sdk.HandlerFunc(func(_ sdk.RequestContext, method string, raw json.RawMessage, _ *sdk.Emitter) (any, *sdk.PluginError) {
		if method == "plugin/shutdown" {
			return map[string]bool{"success": true}, nil
		}
		var p struct {
			ImportLookup  importCatalogInput `json:"importLookup"`
			ConfirmSource bool               `json:"confirmSource"`
			ResolveNames  bool               `json:"resolveNames"`
			SnapshotID    string             `json:"snapshotId"`
			UploadID      string             `json:"uploadId"`
			Kind          string             `json:"kind"`
			ID            string             `json:"id"`
			Offset        int                `json:"offset"`
			Total         int                `json:"total"`
			SHA256        string             `json:"sha256"`
			Data          string             `json:"data"`
			Query         string             `json:"query"`
			LegacyXML     bool               `json:"legacyXML"`
			RawOnly       bool               `json:"rawOnly"`
			Target        Target             `json:"target"`
			Token         string             `json:"token"`
			Source        string             `json:"source"`
			Limit         int                `json:"limit"`
			XML           string             `json:"xml"`
		}
		if json.Unmarshal(raw, &p) != nil {
			return nil, sdk.NewError(-32602, "无效 JSON")
		}
		var value any
		var err error
		switch method {
		case "deadlock/data/chunk":
			value, err = e.dataChunk(p.SnapshotID, p.Kind, p.ID, p.Offset)
		case "deadlock/data/search":
			value, err = e.searchSnapshot(p.SnapshotID, p.Query)
		case "deadlock/data/release":
			e.releaseSnapshot(p.SnapshotID)
			value = map[string]bool{"success": true}
		case "deadlock/upload/start":
			value, err = e.startUpload(p.Total, p.SHA256)
		case "deadlock/upload/chunk":
			value, err = e.appendUpload(p.UploadID, p.Data, p.Offset)
		case "deadlock/upload/finish":
			value, err = e.finishUpload(p.UploadID, p.LegacyXML)
		case "deadlock/upload/cancel":
			e.cancelUpload(p.UploadID)
			value = map[string]bool{"success": true}
		case "deadlock/parse":
			value, err = parseCompatible(p.XML, "本地导入", p.LegacyXML)
		case "deadlock/catalog/import":
			ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
			defer cancel()
			value, err = e.resolveImported(ctx, p.Target, p.Token, p.ImportLookup, p.ConfirmSource)
		case "deadlock/read":
			if p.Source == "" {
				p.Source = "ring"
			}
			if p.Limit == 0 {
				p.Limit = 50
			}
			ctx, cancel := context.WithTimeout(context.Background(), 75*time.Second)
			defer cancel()
			value, err = e.readWithOptions(ctx, p.Target, p.Token, p.Source, p.Limit, ReadOptions{LegacyXML: p.LegacyXML, RawOnly: p.RawOnly, ResolveNames: p.ResolveNames})
		case "deadlock/token/status", "deadlock/token/save", "deadlock/token/delete":
			value, err = e.credential(method, p.Target.Endpoint, p.Token)
		default:
			return nil, sdk.MethodNotFound(method)
		}
		if err != nil {
			return nil, sdk.NewError(-32000, shorten(err.Error(), 2000))
		}
		value, err = e.prepareReply(value)
		if err != nil {
			return nil, sdk.NewError(-32000, shorten(err.Error(), 2000))
		}
		encoded, marshalErr := json.Marshal(value)
		if marshalErr != nil || len(encoded) > 6*1024*1024 {
			return nil, sdk.NewError(-32000, "单次响应异常超限，未截断；请反馈此错误，不要依赖缺失的部分数据")
		}
		return value, nil
	})
	if err := sdk.NewServer(sdk.Metadata{ID: pluginID, Version: "0.1.7", Capabilities: []string{"events"}}, handler).Serve(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
