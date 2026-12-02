package main

import (
	"context"
	"errors"
	"fmt"
	"strconv"
)

// This RPC accepts only identifiers and waiter relationships for one selected
// graph. The XML, SQL text, session names and capture evidence never leave the
// workbench for this lookup. All outgoing SQL is built by the catalog resolver.
const importCatalogNodes = 256
const importCatalogEdges = 4096

type importCatalogInput struct {
	Waits     []string                `json:"waits"`
	Resources []importCatalogResource `json:"resources"`
	Waiters   [][]int                 `json:"waiters"` // [process index, resource index]
}

type importCatalogResource struct {
	Kind       string `json:"kind"`
	DatabaseID string `json:"databaseId"`
	HoBTID     string `json:"hobtId"`
	ObjectID   string `json:"objectId"`
}

type importCatalogResult struct {
	Waits       []*NameResolution `json:"waits"`
	Resources   []*NameResolution `json:"resources"`
	ServerName  string            `json:"serverName"`
	CatalogNote string            `json:"catalogNote"`
	Warnings    []string          `json:"warnings"`
}

func (in importCatalogInput) graph() (Graph, bool, error) {
	var g Graph
	if len(in.Waits)+len(in.Resources) > importCatalogNodes || len(in.Waiters) > importCatalogEdges {
		return g, false, errors.New("导入图补查最多支持 256 个总节点、4096 条等待关系；已保留原图")
	}
	g.Processes = make([]Process, len(in.Waits))
	g.Resources = make([]Resource, len(in.Resources))
	g.Edges = make([]Edge, len(in.Waiters))
	hasKeys := false
	for i, raw := range in.Waits {
		if len(raw) > 512 {
			return g, false, errors.New("等待资源标识超长，未发起目录查询")
		}
		g.Processes[i] = Process{ID: strconv.Itoa(i), Attrs: map[string]string{"waitresource": raw}}
		if _, ok := waitKey(raw); ok {
			hasKeys = true
		}
	}
	for i, raw := range in.Resources {
		if len(raw.Kind) > 64 || len(raw.DatabaseID) > 20 || len(raw.HoBTID) > 20 || len(raw.ObjectID) > 20 {
			return g, false, errors.New("锁资源标识超长，未发起目录查询")
		}
		g.Resources[i] = Resource{ID: strconv.Itoa(i), Kind: raw.Kind, Attrs: map[string]string{"dbid": raw.DatabaseID, "hobtid": raw.HoBTID, "objid": raw.ObjectID}}
	}
	for i, pair := range in.Waiters {
		if len(pair) != 2 {
			return g, false, errors.New("等待关系必须包含两个节点索引")
		}
		p, r := pair[0], pair[1]
		if p < 0 || p >= len(g.Processes) || r < 0 || r >= len(g.Resources) {
			return g, false, errors.New("等待关系引用不存在的节点，未发起目录查询")
		}
		pid, rid := g.Processes[p].ID, g.Resources[r].ID
		g.Edges[i] = Edge{Kind: "waiter", Process: pid, Resource: rid}
	}
	if !hasKeys {
		for _, r := range g.Resources {
			if _, note := resourceKey(r, nil); note == "" {
				hasKeys = true
				break
			}
		}
	}
	return g, hasKeys, nil
}

func (e *Engine) resolveImported(ctx context.Context, t Target, token string, in importCatalogInput, confirm bool) (importCatalogResult, error) {
	var out importCatalogResult
	if !confirm {
		return out, errors.New("请确认所选连接是生成该 XML 的原 SQL Server 实例")
	}
	g, hasKeys, err := in.graph()
	if err != nil {
		return out, err
	}
	if !hasKeys {
		return out, errors.New("XML 中没有可补查的数据库、HoBT 或对象标识；已保留原图")
	}
	m, err := e.openMCP(ctx, t, token)
	if err != nil {
		return out, err
	}
	defer m.close()
	identity, err := readIdentity(ctx, m, t)
	if err != nil {
		return out, fmt.Errorf("无法确认所选连接的 SQL Server 身份：%w", err)
	}
	out.ServerName = field(identity, "server_name")
	if field(identity, "login_name") == "" {
		return out, errors.New("未获得连接登录身份，不能安全核对目录查询上下文")
	}
	graphs := []Graph{g}
	out.Warnings = e.resolveNames(ctx, m, t, identity, graphs)
	out.CatalogNote = "补查实例：" + out.ServerName + "。导入 XML 无法证明原实例身份；" + graphs[0].CatalogNote
	out.Waits = make([]*NameResolution, len(g.Processes))
	out.Resources = make([]*NameResolution, len(g.Resources))
	for i := range g.Processes {
		out.Waits[i] = g.Processes[i].WaitResolved
	}
	for i := range g.Resources {
		out.Resources[i] = g.Resources[i].Resolved
	}
	return out, nil
}
