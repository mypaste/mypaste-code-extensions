# 简报：宿主 0.31.0 放宽表面文档上限；com.mypaste.json 3.0.0 页面内 Prettier + 可编辑 JSON 编辑器

一次迭代、两个仓库、一个功能。读完本简报后先读两仓库文档再动手：
宿主 `~/web/huid/MyPaste` 的 `AGENTS.md`、`docs/PLUGINIZATION.md`、
`docs/DECISIONS.md`（至少 D-1045、D-1046、D-1049、D-1051、D-1054、D-1055、D-1071、
D-1075、D-1084、D-1090）、`docs/IMPLEMENTATION.md`、`docs/PLUGINS.md`；扩展仓库
`~/web/huid/mypaste-code-extensions` 的 `AGENTS.md`、`README.md`、
`THIRD_PARTY_NOTICES.md`。

## 背景事实

- 宿主 HEAD `0f1da79`（0.30.0），`package.json` version 0.30.0，tag `v0.30.0`。
- 扩展仓库 HEAD `56ec6c3`，`plugins/com.mypaste.json` 2.0.0：小页面 + 自带 Go
  运行时 `src/cmd/mypaste-json` + 包内 Prettier（babel、estree）经 Node 调用，
  命令 `format.document` 无 placement，只有本包 surface 可 invoke。
- 根因：宿主 `internal/app/extension_surface.go` 调
  `extension.ReadSurface(root, view, domain.DefaultExtensionTextBytes)`（256 KiB，
  D-1075），`internal/extension/panel.go` 的 `readViewEntry` 拒绝超限文档
  （`PanelTooLargeError`）。Prettier 3.6.2 standalone+estree ≈ 277 KB，
  standalone+babel+estree ≈ 604 KB，都超 256 KiB，所以 1.0.0 打进页面的包永远
  打不开，才被迫改成运行时方案。`scripts/build-surfaces.mjs` 的
  `MAX_DOCUMENT_BYTES = 1 << 20` 是构建自身上限，不是绑定上限。
- 页面 CSP：`default-src 'none'; script-src 'unsafe-inline'; style-src
  'unsafe-inline'; img-src data:; font-src data:` —— 无 eval、无 blob:/data:
  脚本。压缩+eval 方案不可行，页面必须原文携带 Prettier 源码。
- D-1075 原文：固定 256 KiB、不设用户配置；「撤销点：…文字上限的宿主边界没有
  改」。本次撤销正落在其撤销点上，但必须新增决策记录，不得静默修改 D-1075。

## 第 1 项：宿主 0.31.0 —— 放宽表面文档上限

- 目标：让表面文档可以携带 Prettier 这类引擎。把 `internal/app/extension_surface.go`
  的 ReadSurface 传入值从 `DefaultExtensionTextBytes` 改为新的表面文档上限
  **1 MiB**（建议新增 `domain.DefaultSurfaceDocumentBytes = 1024 * 1024`，只影响
  表面文档读取；插件其它文字上限——管道输入、manifest、invoke 等——一律不动，
  仍是 256 KiB 体系）。`NewTextLimit` 的 Min/Max/Default 推导保持不变。
- 必须新增 `DECISIONS.md` 决策（下一个号是 D-1091，写明版本 0.31.0）：说明理由
  （表面文档是宿主包装、CSP 隔离的静态页面，256 KiB 使页面内引擎不可行，迫使
  Prettier 走运行时+Node），说明它落在 D-1075 的撤销点上、只放宽表面文档一个
  路径，并保留「同一指示只有一个所有者」等既有原则。同步更新
  `docs/PLUGINIZATION.md` / `docs/PLUGINS.md` 中所有写着 256 KiB 表面上限的句子、
  `AGENTS.md` 若有相关措辞、`CHANGELOG.md`、`IMPLEMENTATION.md` 当前迭代小节。
- 扩展仓库 `scripts/build-surfaces.mjs` 的 `MAX_DOCUMENT_BYTES` 保持 1 MiB 不变，
  它从此成为真正的绑定上限；两仓库的注释、README、AGENTS.md 里「宿主 256 KiB
  上限」的说法改成 1 MiB（`tests/test_packages.py` 与
  `plugins/com.mypaste.json/tests/test_json_surface.py` 里的 256 KiB 断言同步改）。
- 行为变更必须有测试：宿主加一个「表面文档超过 256 KiB 但低于 1 MiB 能读入」的
  测试（参照 `internal/extension/surface_test.go` 既有写法）；`go test ./...`、
  `go vet ./...`、`gofmt -l`、`bun run typecheck`、页面相关测试与视觉基线全过。
- 交付：宿主本地提交（不推送）+ annotated tag `v0.31.0`（消息示例 "Ship 0.31.0:
  raise the extension surface document ceiling to 1 MiB (D-1091)"，附
  `Co-Authored-By: Claude Code <noreply@anthropic.com>`；仓库本地 git 身份
  见 `git config`，用现值），然后 `bun run build && bun run install:local`
  覆盖安装到 `/Applications/MyPaste Go.app`（不要动 `/Applications/MyPaste.app`）。
  安装后不要移动应用。

## 第 2 项：com.mypaste.json 3.0.0 —— 页面内 Prettier + 可编辑 JSON 编辑器

- 把 Prettier（standalone + plugins/babel + plugins/estree，经
  `scripts/vendor_prettier.py`）重新打进页面 bundle，构建后 ≤ 1 MiB；格式化
  全部在页面内完成，**删除运行时依赖**：manifest 去掉 `runtime` 与内部命令
  `format.document`，扩展仓库删掉 `src/cmd/mypaste-json`、`src/engines/`、
  `official_packages.py` 里的 entrypoint/prettier spec，`src/bridge.ts` 里为
  invoke 加的部分如不再使用则回退。页面底部说明改为「Prettier 内置于页面，
  不需要 Node；不联网、不读取其它条目，复制由宿主执行」。THIRD_PARTY_NOTICES.md
  更新：Prettier 现在直接进入 com.mypaste.json 的页面 bundle。
- 美化结果必须**可编辑**，对齐 u-tools「JSON 编辑器」1.7.1 的功能面：
  1. 编辑区是可编辑的 JSON 文本（textarea 或等价物，样式遵守界面规则：
     直角、底部圆角例外见 D-1071、`data-scheme` 成组的代码表面配色 D-1046、
     列表行材质 D-1049 等不适用处不必硬套）。
  2. 粘贴自动识别：URL Params（`a=1&b=2`）、XML、YAML 粘贴进编辑区时自动转成
     JSON 再排版（实现放在页面内；XML→JSON、YAML→JSON 的转换代码自己写或选
     一个可静态打包的小库，证明供应链收益，记入 README）。
  3. 动作按钮（同一行同一尺寸，D-1051）：JSON → XML、JSON 压缩（minify）、
     JSON 转义（escape 字符串）、JSON 转 TypeScript（生成 interface 定义）。
  4. 底部输入框：JavaScript 表达式过滤，例如 `data.users[0].name` 或
     `.filter(x => x.age > 18)` 风格，对当前 JSON 求值后展示结果。**注意 CSP
     禁止 eval/new Function**：自己实现一个极小的表达式求值器（成员访问、
     索引、数组方法调用、比较与逻辑运算），不要引 gulp 式大依赖；求值失败
     显示可操作错误，不动原数据。这个求值器的作用域只有当前 JSON，不接触
     宿主桥以外的任何能力。
- 桥协议只允许既有通道：`copy`、`save`、`close`、`ready`/`item`/`theme`/
  `result`；编辑后的文本复制仍走宿主 `copyEditedText`。不得新增能力请求。
- 版本 3.0.0，manifest 只保留 `capabilities: ["entity.read"]` 与 `surface`
  （无 runtime、无 commands 或 commands 为空数组——以 `docs/PLUGINS.md` 允许的
  形状为准，解析器不接受就省略字段）。
- 测试：`plugins/com.mypaste.json/tests/test_json_surface.py` 重写——页面构建
  ≤ 1 MiB 断言、Prettier 页面内格式化、粘贴自动转换（URL Params/XML/YAML）、
  四个动作、过滤框成功与失败路径；`tests/test_packages.py` 的 json 包测试更新
  （归档不含 engines/、不含 cmd/）。构建验证：`bun run build:surfaces`、
  `bun run check`、`python3 -m unittest discover -s tests`，并用
  `python3 scripts/build-official.py` 出包、解开 dist 归档抽查内容与 sha256。
- 交付：扩展仓库提交（中文提交消息，风格参照 56ec6c3）+ `dist/` 一起提交 +
  **推送**（该仓库是推送的；宿主仓库永不推送）。推送后 `curl` 校验
  `https://raw.githubusercontent.com/.../dist/index.json`（或仓库实际 feed 路径，
  见 README）已出现 3.0.0 与新 sha256，且下载的归档哈希一致。

## 顺序与边界

1. 先做宿主 0.31.0（无它页面放不下 Prettier），构建安装到本机。
2. 再做扩展 3.0.0、构建、推送。
3. 共享 checkout（两个仓库都无 worktree）：提交前 `git status` 检查，宿主只
   stage 本版本文件，绝不提交 `.playwright-mcp/` 或扩展仓库的临时文件。
4. 安全红线：剪贴板正文、令牌、密钥、私密文件内容不进仓库或日志；0.x 旧数据
   目录 `~/Library/Application Support/MyPaste-Go/` 只读（D-1006）；页面不得
   fetch 网络、不得触碰数据库或文件系统。
5. 未完成项写回 `IMPLEMENTATION.md` / `ROADMAP.md`，不留会话记录。
6. 完成后报告：宿主 tag、安装是否成功、扩展版本、feed 校验结果、未完成项。
