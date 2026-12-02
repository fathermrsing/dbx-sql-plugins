# DBX SQL Server 插件

在一个仓库维护两个独立的 SQL Server 插件。它们各自保留插件 ID、版本、Go 模块、DBX manifest、测试和打包流程；可分别构建、安装和升级。

| 目录 | 用途 | 初始导入版本 |
| --- | --- | --- |
| [`dbx-sql-agent/`](dbx-sql-agent/) | SQL Server Agent 作业管理 | 0.1.3 |
| [`dbx-sql-deadlock/`](dbx-sql-deadlock/) | SQL Server 死锁图查看与锁资源名称补查 | 0.1.7 |

## 测试与构建

依赖 Go、Node.js 和 Make。构建 macOS 包还需要 macOS SDK 与 CGO。测试使用合成数据和本机模拟 MCP，不需要真实 SQL Server 或 Token。

```sh
make test
make build DBX_TARGET=darwin-arm64
```

也可单独使用 `make test-agent` / `make test-deadlock` 或 `make build-agent` / `make build-deadlock`。不指定 `DBX_TARGET` 时用本机平台作为构建目标。开发包位于各插件目录的 `dist/`，未签名，不会自动提交或发布。配置、运行边界及安装方式见 [Agent README](dbx-sql-agent/README.md) 和 [死锁分析器 README](dbx-sql-deadlock/README.md)。

## 来源和发布

- SQL Agent：[原仓库快照 `64ca054`](https://github.com/fathermrsing/dbx-sql-agent/commit/64ca05417c430d14bd239c4703ff1a243c8f809d)。
- 死锁分析器：[原仓库快照 `2f18f46`](https://github.com/fathermrsing/dbx-sql-deadlock/commit/2f18f46e464c5c1fda3518a87e415c9b6b50e488)。

这里按目录导入上述源码快照，历史提交、标签、Release 和已有插件库链接留在原仓库，没有删除、重写或自动迁移。Agent 原 CI 文件保留在插件子目录作为参考，不会在此仓库自动运行；使用上面的根目录命令验证两个插件。当前仓库为私有；如需更新公开的 Agent 发布来源，应先单独决定公开范围和迁移方式。

插件源码按 [Apache-2.0](LICENSE) 发布。第三方许可证与归属说明保留在各目录。
