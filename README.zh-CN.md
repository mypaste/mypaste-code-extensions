# MyPaste 代码扩展

[English](README.md) · 简体中文

为 [MyPaste](https://github.com/zhanghuid/mypaste-go) 提供的独立代码格式化与
跨设备同步扩展。

本仓库与 MyPaste 应用有意分开。扩展是本地的 `.mypaste-plugin` 包，由用户显式
安装，并按 manifest 摘要逐次授予能力。这里的任何东西都不会自动更新、自动
运行、在运行期下载代码，或直接写剪贴板。

## 仓库布局

| 路径 | 放什么 |
| --- | --- |
| `plugins/` | 可安装的包，一个插件 ID 一个目录。 |
| `sources/` | 由另一种运行时加载的伴生插件，不是 MyPaste 包：`ypm-plugin-luoxue` 是音乐扩展按 URL 安装的 YesPlayMusic 插件。 |
| `servers/` | 自带 Go 模块的服务端组件；`mypaste-relay` 是中继服务。 |
| `dist/` | 市场 feed 的源：`index.json`、每个包当前的归档与校验和，以及存放已下架包的 `dist/archive/`。 |
| `scripts/` | 构建、打包与发布，每条规则只有一个所有者。 |
| `tests/` | 面向包、feed 与页面的 Python 测试。 |

事实来源是私人的工作仓库；`mypaste/mypaste-code-extensions` 是它的公开镜像，
发布时按这个顺序推两处。

## 包的种类

所有包都使用 MyPaste 插件协议 v3。v3 有两种角色：

- **表面**——有 UI。交付一个页面，页面自己画界面，只通过表面桥接触宿主。
  除非 manifest 同时声明 `runtime`，表面不运行进程；code-edit 声明了，用于
  它自带的格式化。
- **能力**——没有 UI，只有命令。声明了展示位的命令由宿主展示，其余由表面
  通过注册表集成。

每个 manifest 还声明 `kind`（`"ui"` 或 `"command"`），表明包的构建形态。
打包脚本拒绝 `kind` 与形态不符的 manifest，feed（`dist/index.json`）也带
这个字段。

本仓库包含：

- **脚本能力包**（`plugins/mypaste.*`）——run-script 扩展，由
  `scripts/package.py` 从纯源码打包；语言表见下文。
- **二进制能力包**（`plugins/com.mypaste.ferry`、
  `plugins/com.mypaste.link-mime`）——编译后的 Go 程序，由
  `scripts/build-official.py` 构建。
- **设置页包**（`plugins/com.mypaste.sync`、`plugins/com.mypaste.hosts`、
  `plugins/com.mypaste.data-settings`、`plugins/com.mypaste.data-stats`、
  `plugins/com.mypaste.extract`、`plugins/com.mypaste.hoppscotch`、
  `plugins/com.mypaste.mail`、`plugins/com.mypaste.music`、
  `plugins/com.mypaste.colors`）——一份
  `panel.html`，sync、hosts、extract、hoppscotch、mail、music 与 colors
  另加编译后的 Go runtime；
  hoppscotch 的页面写在 `src/panel.html`，由 `scripts/build-surfaces.mjs`
  压缩成 `panel.html` 后（菜单页上限 256 KiB）再由
  `scripts/build-official.py` 打包。`plugins/com.mypaste.url-tool` 是没有
  runtime 的同一种菜单包，页面由包自己的 `scripts/build.mjs` 从
  `src/panel.html` 与 `src/main.ts` 生成并提交。
- **表面包**（`plugins/com.mypaste.calculator`、
  `plugins/com.mypaste.code-card`、`plugins/com.mypaste.code-edit`、
  `plugins/com.mypaste.diff-view`、`plugins/com.mypaste.httpstat`、
  `plugins/com.mypaste.image-edit`、`plugins/com.mypaste.json`、
  `plugins/com.mypaste.sql`、`plugins/com.mypaste.timestamp`、
  `plugins/com.mypaste.translate`、
  `plugins/com.mypaste.link-inspector`、
  `plugins/com.mypaste.response-inspector`）——各自一个页面；code-edit、
  httpstat、response-inspector 与 translate 另带 runtime 与内部命令；
  calculator、json 与 sql 把引擎打进页面；link-inspector 经注册表调用链接
  识别能力并直接渲染链接；见下文「表面包」。
- **官方包**（`plugins/com.mypaste.*`）——上面的二进制与表面，由
  `scripts/build-official.py` 构建；见下文「官方包」。
  `scripts/official_packages.py` 是这份清单的唯一所有者；
  `scripts/package.py` 从不打包或校验它们。

### 脚本能力包

每种语言有一个格式化包：

| 语言 | 格式化 |
| --- | --- |
| PHP | `mypaste.format-php` |
| JSON | `mypaste.format-json` |
| JavaScript | `mypaste.format-javascript` |
| TypeScript | `mypaste.format-typescript` |
| HTML | `mypaste.format-html` |
| Python | `mypaste.format-python` |
| Go | `mypaste.format-go` |
| Rust | `mypaste.format-rust` |

每个都只申请 `entity.read`。格式化返回文本，从不写剪贴板。它不能读历史、用
文件、联网或执行任意命令。它不声明 `placement`，宿主因此从不直接展示：由
表面通过注册表集成。语言是包自己的内部概念，宿主从不推断。语法高亮不再作为
能力包存在：code-edit、code-card 与 sql 三个表面用自己的分词器渲染（见
「表面包」）。

## manifest 版本 3

所有 manifest 都是 `"manifestVersion": 3`，每条命令声明它作用于哪些实体形态：

```json
"commands": [{
  "id": "format",
  "title": "格式化 JSON",
  "forms": ["text"],
  "output": ["text"],
  "capabilities": ["entity.read"]
}]
```

`forms` 使用宿主的实体树：`text`（`plain`、`rich`）、`link`、`color`、
`media`（`image`、`audio`、`video`）与 `file`（`document`、`archive`、
`folder`、`other`）。声明匹配整棵子树，所以 `text` 同时覆盖纯文本与富文本。

`output` 声明命令产出的实体；宿主据此裁决结果能否另存或复制。缺省与
`forms` 相同。

命令上的 `capabilities` 声明这一条命令自己需要哪些服务。宿主在把实体交给命令
之前会检查它，而表面集成正是把缓冲区当作管道输入交过去——所以每个格式化器
都在这里重复声明 `entity.read`。它只能收窄包的授权，不能扩大。

`placement` 声明宿主自己在哪里展示命令：

| placement | 出现位置 |
| --- | --- |
| `palette` | Cmd+K 命令面板 |
| `card-action` | 当前实体卡片/预览的动作行 |
| `trigger` | 后台触发器（宿主 D-1024），不占界面 |

命令可以不声明 `placement`：那它就是**纯能力**，宿主从不展示，只由表面通过
注册表（0/1/N，命中键只有实体类型）集成。

`kind` 对交付 `surface` 的包是 `"ui"`，其余是 `"command"`。manifest 可以
省略它（宿主按形态推导），但写了就必须一致。`ui` 包还可以声明 `runtime` 与
没有 `placement` 的内部命令；runtime 使用 v2 行协议，只有该包自己的表面
能看到或调用这些命令。

能力使用宿主的封闭服务清单，并只申请足以完成工作的最小一项：
`entity.read`、`entity.save`、`copy`、`clipboard.write`、`entry.payload`、
`secret.read`、`network.outbound`、`network.managed`、`storage.plugin`、
`companion.read`、`backup.schedule`、`boards.control`、
`saved-searches.control`、`backup.sync`、`data.read`、`asset.read`、
`settings.data`。`surface.network` 是唯一只向官方包
开放的页面授权：放宽本包表面文档的页面策略，让页面加载它要渲染的内容
（宿主 D-1100）。`network.inspect` 是只向官方包开放的宿主服务：宿主取一次
用户输入的公开 HTTPS 地址，回答状态、响应头、跳转链与证书摘要（宿主
D-1131）。`network.managed` 与 `network.outbound` 同时声明：一次请求可以
自报目的地，按次校验（最多 32 条），宿主仍是唯一代理（宿主 D-1297）。

`scripts/package.py` 拒绝缺少或误用这些字段的包，也拒绝仍带 v2 词汇
（`surface: "editor"`、`appliesTo`、`global`、`menus`、`workbench`、
`languages`）的 manifest：读不懂的声明在构建时失败，而不是带着问题上架。

## 表面包

`com.mypaste.calculator`、`com.mypaste.code-card`、`com.mypaste.code-edit`、
`com.mypaste.diff-view`、`com.mypaste.httpstat`、`com.mypaste.image-edit`、
`com.mypaste.json`、`com.mypaste.timestamp`、`com.mypaste.link-inspector`、
`com.mypaste.translate` 与 `com.mypaste.response-inspector` 各自交付一个页面。
code-edit 另外交付 runtime 与内部命令，用于自带格式化（3.3.0）；httpstat 的
runtime 发出它所计时的那一次请求（见下文「HTTP 计时」）。json（3.3.1）是纯表面包：Prettier 的
standalone 构建加 babel、estree 两个插件打进页面本身，格式化、转换与过滤都在
文档内完成，不需要 Node，也没有 runtime。工作区是两列：左侧只读显示条目原文，
右侧接收全部结果（打开时的美化、压缩、转义、XML、TypeScript、过滤结果与粘贴
转换），原文既不会被改写，也不会被自己的结果盖住。calculator（1.1.0）同样是
纯表面包：被打开的文本成为一张稿纸，每一行都在文档里按顺序求值（见下文
「计算稿纸」），复制与保存仍经宿主。同一份文档同时是设置窗口的菜单页与 ⌘K
里的一行：从那里打开时稿纸是空的，复制会记成一条新条目，保存按钮不出现
——菜单通道没有保存。link-inspector 同样是纯表面
包：它经注册表调用 `com.mypaste.link-mime`，再按 MIME 选渲染器把链接显示出来
（见下文「链接类型」）。httpstat（1.0.1）则相反：页面与它的 Go runtime 一起
交付，请求由 runtime 发出，所以浏览器在跨源时藏起来的分段仍然测得到（见下文
「HTTP 计时」）。response-inspector（1.0.2）同样带 Go runtime，但那次请求归
宿主：沙箱页面读不到跨源响应的头，也没有任何证书接口，所以 runtime 经
`network.inspect` 请宿主代取，SSRF 规则只在一个地方执行（见下文
「响应头与证书」）。translate（1.0.0）也是带 runtime 的表面：页面负责对照排版与
单词卡片，运行时经宿主的 `network.outbound` 代理只向 translate.googleapis.com
发原文段落（见下文「翻译对照」）。宿主读取表面文档的上限是 1 MiB（宿主仓库
D-1091），构建出的页面都在此之内。其余包不运行进程：

```json
"surface": {
  "entry": "preview.html",
  "forms": ["text"],
  "role": "open",
  "chrome": "page"
}
```

`forms` 声明表面适配的实体，`role` 是以下之一：

- `open`——「打开这个实体」的目标（卡片被双击、且它是默认表面时）。
  code-card（6.3.0）、calculator、code-edit、diff-view、httpstat、image-edit、
  json、timestamp、link-inspector、translate 与 response-inspector 声明它。
- `preview`——画进剪切坞的卡片预览。目前没有包声明它：code-card 一直声明它，
  6.0.0 起改为以自己的整页打开。

`chrome` 可选，且只有 `open` 表面能声明 `"page"`：卡片外框整块归页面，宿主
隐藏自己的页眉与页脚，页面经桥的 `close` 请求关闭。省略时保留宿主卡片
（`"host"`）。code-card（6.3.0）、code-edit（3.7.1）、diff-view（3.2.1）、
httpstat（1.0.1）、json（3.3.1）、link-inspector（1.0.0）、timestamp（1.1.0）
与 response-inspector（1.0.2）声明 `"page"`；image-edit 保留宿主卡片。

宿主把页面放进沙箱 frame，并中介这些操作：读取本次调用的条目、把文本或图片
另存为一条新历史、复制文本或图片、关闭。别的什么都到不了它——没有宿主绑定、
没有资产路径、没有别的条目。需要与相邻条目对比的表面声明 `companion.read`
并主动索取；相邻条目由宿主挑选，页面没有任何浏览历史的途径。

v3 移除了宿主工作台：没有缓冲区交换、没有宿主画的编辑器工具栏、也没有宿主画
的文档动作行（宿主 D-1065、D-1068）。每个页面自己画控件。例如 code-edit 的
页面按 GitHub 网页编辑器画整条 chrome：可编辑标题的标签页，一条工具栏（「语言」
与「格式化」两个下拉 + 复制与保存图标），行号槽与代码面，底部状态栏。高亮对比
与 JSON 编辑器沿用同一条 chrome。对照页的工具栏是语言徽标加复制、保存；
JSON 页把同一行铺成一排图标——美化、压缩、转义为字符串、XML、TypeScript 与
复制——行尾是「保留转义」开关，决定右侧结果把 `\uXXXX` 与 `\/` 显示为字符还是
按转义写法重新生成；
表达式过滤框放在「原始」面板的标题行里。「格式化」
下拉把注册表变成一张扁平菜单，「语言」下拉决定分词器与内置操作。「格式化」
始终带有编辑器自带的、针对识别语言的内置操作——Go、
JavaScript、TypeScript、Python、Rust、PHP、HTML、CSS、JSON、YAML、SQL 与
Shell，外加 SQL 压缩——通过本包 runtime 以 `format.go`、`compress.sql` 之类
的命令 id 调用，因此不安装任何其他包也能格式化；所有语言都在扩展内完成，
不依赖本机是否安装 gofmt、rustfmt、Python、Prettier 或其它工具。每个操作
各生成「全文」与
「选区」两个动作，按格式化 / 压缩分组（未知能力 id 进入「其它」）；关键字
大小写是「本地」动作，不需要 runtime。其他包提供的格式化能力会作为额外一行
加入菜单并标注来源，但内置已经为该语言提供的操作绝不重复出现：内置优先。
声明了 placement 的命令属于宿主的卡片动作，不会成为这里的菜单行。没有任何
适用操作时（纯文本没有格式化器），菜单用一行说明，而不是声称缺少能力包。
语法高亮是页面自己的分词器，覆盖全部十二种语言——与卡片预览同一个——所以
从不依赖已安装的包。选区动作由页面切片、对切片调用同一条全文命令、再拼回缓冲区，
能力本身不需要知道选区。当前不适用的动作（没有选区的选区动作、没有关键字的
语言里的关键字大小写）留在菜单里置灰，而不是消失。当前
宿主会用 `forms` 补全缺省的 `output`，token 命令在线上也是文本；在线上出现
「是否声明」之前，code-edit 仍把协议固定的 `highlight` id 挡在格式化列表之外
（`highlight` 命令返回 render token 而非文本），并只把
`format` / `compress` 当作文本。

- `{v: 1, type: "registry", requestId, forms}` → `{v: 1, type: "result",
  requestId, ok, commands: [{pluginId, commandId, title, description?,
  output?}]}`——适配这些实体形态的能力命令。
- `{v: 1, type: "invoke", requestId, pluginId, commandId, text}` → `{v: 1,
  type: "result", requestId, ok, output?, diagnostics?, render?}`——对当前
  缓冲区运行一条命令。格式化消费 `output`；宿主转交的 `render` 携带
  有界的 `{text, kind}` token，本页面不使用，因为自己的分词器是唯一的
  高亮。

文本另存与复制以精确键的消息过桥（`{v: 1, type: "save", requestId, text,
title}` 与 `{v: 1, type: "copy", requestId, text}`）；宿主对文本再校验一次
——1 MiB、UTF-8、无控制字符——并按 `requestId` 把结果报回。另存写入一条新
历史条目，从不替换原条目。

宿主在页面的 `{v: 1, type: "ready"}` 之后带回 `item`，并立即再发
`{v: 1, type: "theme", scheme: "light" | "dark", tokens: {"surface": "…"}}`
（宿主 D-1042、D-1043）。这个 scheme 是 MyPaste 从自己的外观设置解析出来的，
沙箱 frame 的 `prefers-color-scheme` 看不到它，所以页面按 `:root[data-scheme]`
上色，媒体查询只作为消息到达前显示的值。`tokens` 带的是该 scheme 解析出的
值——颜色与两个字体栈——键是宿主自己的 CSS 自定义属性名去掉 `--`。每个页面
把每个值镜像为 `--mp-<name>` 并在 CSS 里优先使用，自己的调色板作为旧宿主的
回退。读者在页面打开期间改外观或主题时，宿主会重发整对消息。

对比文档就地编辑：在任一窗格的任何位置——文本、行号、表头或最后一行之下的
空白——单击一次就打开该侧的编辑器；点击落在已渲染的行上时，光标在指针下，
否则在该侧末尾；拖选文本仍是选择。输入时只重绘另一列，最多每 150 ms 一次
（长文本重绘本身变慢时进一步退避），编辑器从不等 diff。两个窗格是一个
两列网格，行号各归各侧。

关闭属于画卡片的一方。默认的宿主外框下，MyPaste 画唯一一个关闭控件，页面不得
再画第二个；三个页面外框的表面自己在标签条右端画一个方形关闭按钮，经桥请求
关闭。Escape 同样请求桥关闭，但先退出页面自己的模式：打开的下拉，或对比页面的
编辑模式。页面遵循宿主的视觉规则（宿主 D-1099）：圆角只来自同一套阶梯——控件
6px、卡片与弹出层 10px、面板与对话框 14px，指示条与滚动条是胶囊；只有圆就是
形状本意的地方（如状态点）才用 50%。

### 计算稿纸

`com.mypaste.calculator`（1.1.0）把一条文本条目当作计算稿纸打开。它是纯表面包：
`src/evaluate.ts` 就是全部引擎，与 `src/main.ts` 一起打进 `preview.html`，没有
进程、没有网络，也不读其它条目。

页面有两种挂载（宿主 D-1234）：文本条目打开时稿纸已经写好；设置窗口的菜单页
与坞里的 `Ctrl+Alt+K` 打开同一份文档，稿纸是空的，不必先有一条记录就能开始
计算。菜单通道没有保存，所以菜单页不画保存按钮：复制才是把这张稿纸变成新
条目的一步，状态行会这样说明。

每一行都在同一个作用域里按顺序求值：

- 空行、以 `#` 或 `//` 开头的行是备注；行内出现的 `#` 或 `//` 之后是注释；
- `名字 = 算式` 定义变量，后面的行可以直接使用（`单价 = 12.5`、`单价 * 3`）；
  名字可以是中文，区分大小写；内置名字不能赋值；
- `ans` 是上一行的结果，稿纸因此像一张流水账；
- 出错只影响自己那一行：它不定义任何名字，也不阻断下面的行。

语法是 `+ - * / ^`（`**`、`× ÷ −` 同样可用）、括号、隐式乘法（`2(3+4)`、
`2pi`）、`%` 与 `°`。行尾的 `%` 是百分之一；在 `+` 或 `-` 右边时，它是左侧数值
的百分比，与袖珍计算器一致（`200 + 10%` 得 220）。行尾的 `°` 把角度换成弧度
（`sin(90°)` 得 1）。函数：`abs sqrt cbrt sign floor ceil trunc round min max
hypot pow mod log ln log2 exp sin cos tan asin acos atan atan2`；常量：`pi`
（`π`）、`e`、`tau`。

结果按千分位显示（`1,234,567`），复制时是纯数字（`1234567`）；超出 `1e-6`–`1e15`
的值改用科学计数法。回车新增一行，↑/↓ 在行间移动，空行上按退格删除该行，⌘B
新增备注行，⌘⏎ 把当前结果带入下一行，⌘C 复制当前行的结果（有选中文本时除外），
⌘S 保存，⌘R 清空。点击结果即复制。

复制与保存都经桥接交给宿主：宿主拥有剪贴板与数据库，页面请求把整张稿纸存成
一条名为「计算稿纸」的新文本条目。稿纸本身活在打开的文档里，就像一张真的草稿
纸：沙箱页面没有自己的存储，卡片关闭后不会恢复（要留就保存）。

### 链接类型

`com.mypaste.link-inspector` 与 `com.mypaste.link-mime` 是同一个功能的两半，
也是 v3 组合路径的示例：识别器是二进制包，命令没有 `placement`，宿主不把它
列进任何菜单，只有别的表面来问时才调用。检查器打开一条 `link` 条目，先问
注册表有哪些能力适配链接，再在宿主返回的答案里找到识别器的
`{pluginId, commandId}` 对，用它和链接文本发起调用。页面从不自己拼命令名；
识别器缺失或停用是页面上的一种可见状态，而不是一次失败的调用。

识别器离线推断 MIME，只依据 URL 文本，顺序是：`data:` URL 自带媒体类型、
协议（`mailto:` → `message/rfc822`，`magnet:` → `application/x-bittorrent`）、
路径扩展名（`.png` → `image/png`，`.docx` → OOXML 文档类型）、仅在扩展名无法
识别时查已知站点、查询参数里的文件名提示（`?filename=…`、`?format=…`），
最后是 `http(s)` 的网页默认值或 `file:` 的 `application/octet-stream`。类型、
站点、协议与各自的标签都只在同一份数据文件
（`src/internal/linkmime/mime-types.json`）里，并嵌入二进制；优先级与结果文档
由 Go 代码所有。它不抓取链接本身：`network.outbound` 只能到达已声明的主机，
而从 URL 推断是无需联网时唯一诚实的答案。结果带 `confidence` 与 `evidence`
列表，页面用只读查表把这两个封闭词集翻成中文；版本更新的结果文档整份拒绝，
不画一半。

类型确定之后，检查器负责渲染。它声明宿主只向官方扩展开放的
`surface.network` 能力（宿主 D-1100）：这条能力只放宽**这一个表面文档**的
策略，别的页面、菜单与插件路径都不变，页面因此可以自己加载链接。图片、视频
与音频交给浏览器自己的 `<img>`、`<video>`、`<audio>`；`data:` 内容在本地
解码，不经过网络；JSON、XML、HTML、CSV 等文本抓回来后格式化再画——JSON 能
解析就缩进，HTML 只显示源码、从不执行，每份内容最多显示 20 万个字符。PDF、
压缩包没有页面内渲染器，跨域的 JSON 端点可能拒绝读取（CORS），主机也可能
超时；这些情况都会把预览区换成一张卡片，写清尝试了什么、为什么停下，并提供
重试与复制链接。选渲染器之前，页面先问服务器要发什么：一次 `HEAD` 读回
`Content-Type`，若响应头给出的是另一种类型——例如路径没有扩展名、识别器只能
按网页兜底的那种链接——就以实测类型为准，按它真正的样子渲染。预览标题栏在
渲染器旁边显示实测类型，推断与服务器不一致时一眼可见；服务器拒绝 `HEAD` 或
不允许跨域读取时，仍用识别结果。识别器仍然不抓任何东西：两半各守其职，只有
被要求显示链接的页面才联网。

### HTTP 计时

`com.mypaste.httpstat`（1.0.1）把一条链接条目打开成一份计时报告：发一次 GET，
把这次请求的各阶段画成瀑布图、列成表格，并留下响应头。图沿用终端里那张：
每段的名字与耗时画在它那截色条上方，累计刻度（解析完成 / 握手完成 / 开始响应 /
总计）挂在色条下方、对准各自结束的边界处虚线上，一段的终点不必自己相加就能读
出来。新的报告会自己画出来：每段色条按各自的时长长到位，累计刻度在色条到达它
的边界时落下；改变窗口大小只重画、不重播，系统偏好减少动态效果时整段跳过。
它是 code-edit 那种 runtime 形态：卡片整块归页面，计时发生在包的 Go
二进制里，经包自己的内部 `probe` 命令调用——这条命令没有 `placement`，只有本包
的表面能到达它（D-1084）。

请求由 runtime 发出，因为浏览器答不了这个问题：响应没有
`Timing-Allow-Origin` 时，Resource Timing 会把跨源的 DNS、连接与 TLS 全部
藏起来，页面里的 `fetch` 只能测到自己的排队时间。Go 的
`net/http/httptrace` 逐跳报时，报告因此带着 `dns`、`connect`、`tls`、
`server`、`transfer` 与 `total`，以及累积刻度 `namelookup`、`pretransfer`、
`starttransfer`——和 curl 打印的是同一套时钟。不跟随重定向
（`CheckRedirect` 直接返回 `ErrUseLastResponse`）：计时属于被请求的那个地址，
3xx 显示自己的状态与 `Location`。正文最多读 8 MiB 再丢弃，传输时间才是真的；
整次请求以 8 秒为上限（低于宿主对非官方包调用的 10 秒预算）；长连接与自动
压缩都关掉，数字不会被一条热连接美化；正文本身既不保留也不显示。

页面不加载任何子资源，也不声明 `surface.network`，因此保持宿主封闭的策略；
唯一打开套接字的是 Go 进程，而且只对条目里的那个地址开一次。页面画的东西经
命令的 `output` 以 JSON 返回：地址可以改写后重新计时，复制报告和其它表面一样
走宿主的剪贴板服务。

### 响应头与证书

`com.mypaste.response-inspector`（1.0.2）把一条链接条目打开成一份检查报告：
服务器真正返回的状态、全部响应头、跳转链，以及 TLS 版本、密码套件与证书链。
顶部读成一排磁贴——状态、协议、耗时、响应头数、重定向数与 TLS 版本——有跳转时
最终地址挂在下面，响应头是一张发丝线表格，每张证书是一张卡片，写着它的通用名、
角色、有效期、密钥与 SHA-256 指纹。

页面自己做不到这件事：跨源 `fetch` 的 CORS 只暴露少数几个安全响应头，浏览器
也没有任何接口能读到证书。与 httpstat 不同的是，runtime 也不持有套接字——问题
问的是服务器发了什么，不是连了多久，所以由宿主经 `network.inspect` 取这一次
请求（宿主 D-1137、D-1169），runtime 的内部 `inspect` 命令没有 `placement`，
只有本包的表面能到达它，它把收到的地址原样转给宿主。宿主只接受一个 `https://`
地址，解析并钉住实际拨号的 IP（第二次 DNS 答案改不了方向），端口取地址里的
那个，公网主机与本机、内网（回环、私有、链路本地与 CGNAT）都在范围内，每一跳
跳转都重新校验，不读正文，响应头最多留 32 KiB，8 秒为上限。

验证不通过是答案的一部分，不是错误：宿主完成握手，自己用系统根证书与服务器
出示的中间证书验证链，把原因连同 `verified: false` 一起返回，所以过期或自签名
的证书仍会被完整描述，旁边标着「验证失败」。页面不加载任何子资源，也不声明
`surface.network`；每个检查到的值都用 `textContent` 写入，复制报告与其它表面
一样走宿主的剪贴板服务。

### 翻译对照

`com.mypaste.translate`（1.0.0）把一条文本条目打开成一份对照阅读页：原文按自己的
段落节奏排开，每段下面跟着它的译文，段距与行距保持不变，所以两种语言可以逐段
对照，网页式排版读起来还是原来那一段。翻译默认不开：页面先只显示原文，点一次
「翻译」才开始，状态行写明原文会分段发往 Google 翻译、结果只留在本页。译文只
存在内存里，关闭页面即消失；唯一留下的偏好是目标语言。

每段进入视野时才排队翻译，最多三个请求同时进行，译文按段落各自到位，阅读不必等
全文。目标语言默认「自动」：源文是中文就译成英文，其余都译成简体中文；下拉里
也可以指定简体中文、繁體中文、English、日本語、한국어、Français、Deutsch、
Español、Português、Русский 或 Italiano。切换方向会清空已译段落并重新排队；单段
失败只影响那一段，旁边给出「重试」，其它段落继续。段落里的每个单词都可以点：
释义卡片贴着单词打开，写着音标（或转写）、词性、常用义与反向释义词；卡片底部的
「复制释义」经宿主的剪贴板服务写入，点卡片外面或按 Esc 只关卡片。

与 httpstat 相同的 runtime 形态：页面通过本包内部的 `translate.paragraph`、
`translate.word` 与 `translate.settings` 三条命令取译文、查词与读写阅读偏好，
它们都没有 `placement`，只有本包的表面能到达（D-1084）。网络归宿主：manifest
只声明 `translate.googleapis.com` 一个目的地，运行时经 `network.outbound` 让
宿主代理发那次请求，页面不声明 `surface.network`，也不知道代理地址与头策略。
只有原文段落会发出去，条目里的其它内容不发送；译文与释义从不写回条目，也不进
数据库。

### 代码卡片

代码卡片把条目画在 canvas 上并导出一张 PNG；不联网，页面也没有宿主绑定。
6.0.0 让页面自己就是卡片：声明 `"role": "open"` 与 `"chrome": "page"`，宿主
不再画页眉和底部动作条，页面在最右画自己的关闭按钮（方块 X），Esc 也归页面
——先关打开的浮层，再按一次才经桥关闭。工作台沿用 5.0.0 的 Carbon 编辑器
（carbon.now.sh）布局：40 px 工具栏上是主题与语言两条下拉、设置、复制、导出
拆分按钮与关闭按钮；中间一块画布把卡片连同导出留白一起居中；316 px 的设置
浮层上方是背景条（宿主的底色、透明和 Carbon 的八个颜色），下方紧跟十六进制
输入，再往下是「窗口 / 编辑器」两栏。背景只在浮层里选：5.0.0 工具栏上的色块
重复了同一组十个选项，已经去掉。卡片沿用 Carbon 的尺寸：48 px 窗口带、
16 / 18 / 18 px 内边距、133% 行高和 20 px / 68 px 投影，圆角则取宿主的阶梯。
默认配色仍是 4.0.0 的「跟随宿主」：它读宿主的代码表面与语法令牌，所以导出的
图片和读者正在看的编辑器一致；另有七套内置配色（三浅四深）供刻意选择。侧栏
可选 macOS / Windows / 无窗口、行号、11–20 px 字号、100–200% 行高、两轴各
16–128 px 留白、投影偏移与模糊、自适应或固定宽度，以及透明或十六进制背景；
导出为 1× 或 2×。

6.0.0 还修好了文字进入卡片的路径。分行时曾经丢掉每个词元的 kind，于是每张卡
都被画成一种颜色；现在 kind 跟着词元走，画布上用的是该类词元的调色板颜色。
宽字符（中日韩文字、全角符号、emoji）在量宽与绘制时各占两格，中文不再压住
后面的文字，也不再提前换行。每条条目按自己的内容判读：新条目到达时语言下拉
回到「自动识别」，不会用上一条选过的语言去扫描这一条。单行内容在绘制前重新
排版——JSON 走自己的解析器，HTML 与 CSS 走保守的大括号与标签重排器，括号或
标签不闭合、以及含 `script`、`style`、`pre`、`textarea` 这类原样文本元素的
文档一律原样返回，不做修补；本来就有换行的内容是作者自己的排版，照原样绘制，
JavaScript、TypeScript、Go、Rust、PHP、SQL 以及空白有语义的语言永不重排。
整个页面仍是一个文档加一段打包脚本：没有 runtime，没有网络，也不下载字体。
没有照搬 Carbon 的部分：SVG 导出（卡片只在 canvas 上量一次、画一次）、图片或
渐变背景（文件输入会多出一条数据路径）、下载字体与上百种语言包（每种语言都是
页面自己持有的一张小关键字表）。

6.1.0 让窗口按真正画出的字形定宽。自适应宽度以前把字符数乘以固定的 0.602 em
字宽，字体比它窄时卡片右边就会空出一条，比它宽时右侧内边距又会被吃掉；现在
布局向画布要每个词元的 `measureText`，绘制也按同一份量值推进，所以卡片就是
文本本身加 16 / 18 px 内边距，极短的源码只保留窗口控件所需的 96 px 下限。
工具栏同理：下拉的宽度跟着它最长的选项走，不再固定在 216 / 168 px 的空盒子里，
标签不会再被一段空工具栏围住；选中一项之后也不会留下浏览器在 40 px 控件里画的
2 px 强调色描边——聚焦只体现为抬起的底面和被点亮的图示，一个指示，没有边框。

6.2.0 让长行折在页面里，而不是把页面撑宽。工作台按舞台真正给出的宽度排版，
长行就在那里折行——有空格时断在空格处，只有整行都放不下的词才被切断——页面
因此不再出现横向滚动条；「编辑器」栏的「自动换行」可以关掉，保留一条长行。
同一版把内容变成可编辑：工具栏的铅笔在卡片上方展开编辑区，边打边重绘，Tab
缩进两个空格，Esc 只收起编辑区、不关闭面板。改动只属于这一次打开——不写回
条目，关掉之后历史保持原样。

6.3.0 把编辑放进卡片本身。点一下卡片，光标就落在点到的字符上——布局记下每
一行画出的文字在源码里的起点，折过行也照样对得准——卡片当场换成同一张卡片：
调色后的正文后面压着一个透明文本框，位置和字号都不动，也不再展开第二块区域；
Tab 缩进两个空格，Esc 或点卡片外面回到画布。工具栏的铅笔进入的是同一处，宽度
依旧跟着输入走。

源码：

```
plugins/com.mypaste.calculator/ 计算稿纸（自带表达式引擎；一行一算式、变量与
                                 备注；复制与保存交给宿主；同一页面也是设置
                                 菜单页；没有 runtime）
plugins/com.mypaste.code-card/
  mypaste.plugin.json
  src/main.ts          入口、控件、状态行
  src/bridge.ts        宿主桥（页面一侧的视角）
  src/card.ts          调色板、布局与画布绘制
  src/tokenize.ts      卡片自己的分词器与语言表
  src/format.ts        单行内容的重新排版（JSON、HTML、CSS）
  src/preview.html     标记、样式与 <!--bundle--> 占位
  preview.html         生成物：归档里带的页面

plugins/com.mypaste.code-edit/   编辑器（自己的分词器、语言表与桥；
                                 可编辑标题的标签页 + 「语言」与「格式化」
                                 两个下拉，后者由注册表驱动；cmd/ 是
                                 runtime，engines/ 是随包交付的格式化脚本）
plugins/com.mypaste.diff-view/   对比页面（自己的 diff 引擎与语言表；
                                 读取 companion）
plugins/com.mypaste.httpstat/
  mypaste.plugin.json
  src/main.ts                    入口、控件与页面绘制
  src/bridge.ts                  宿主桥（页面一侧的视角）
  src/report.ts                  报告的解析、分段、刻度与复制文本
  src/preview.html               标记、样式与 <!--bundle--> 占位
  src/cmd/mypaste-httpstat/main.go  runtime：读一行请求，写出 JSON
  src/internal/probe/probe.go    带 trace 的 GET 与它生成的报告
  preview.html                   生成物：归档里带的页面

plugins/com.mypaste.translate/
  mypaste.plugin.json
  src/main.ts                    对照排版、按段入队的翻译与单词卡片
  src/bridge.ts                  宿主桥（页面一侧的视角）
  src/text.ts                    段落切分、分词与运行时答复的解析
  src/preview.html               标记、样式与 <!--bundle--> 占位
  src/cmd/mypaste-translate/main.go  runtime：内部命令与阅读偏好
  src/internal/host/client.go    宿主行协议（network.outbound / storage.plugin）
  src/internal/provider/provider.go  请求构造、分段与 Google 答复的解析
  preview.html                   生成物：归档里带的页面

plugins/com.mypaste.image-edit/  图片编辑器（自己的画布工具：画笔、矩形、
                                 箭头、马赛克、文字、取色器；两行工具栏上
                                 有粗细、弧度、圆角、间距与阴影）
plugins/com.mypaste.json/        JSON 编辑器页面（Prettier 打进文档，另有自己
                                 的 XML / YAML / TypeScript 转换与表达式求值；
                                 没有 runtime，只复制）
plugins/com.mypaste.link-inspector/ 链接类型页面（打开链接、在注册表里找识别
                                 器、画它返回的文档并渲染链接；无 runtime，
                                 只复制，会加载远程内容）
plugins/com.mypaste.link-mime/   链接识别器（Go，无 placement：只凭 URL 文本
                                 推断 MIME；类型表与站点表是同一份嵌入的 JSON
                                 文件）
plugins/com.mypaste.response-inspector/
  mypaste.plugin.json
  src/main.ts                    入口、控件、磁贴、响应头表与证书卡片
  src/bridge.ts                  宿主桥（页面一侧的视角）
  src/report.ts                  报告的解析、有效期与复制文本
  src/preview.html               标记、样式与 <!--bundle--> 占位
  src/cmd/mypaste-response-inspector/main.go  runtime：转交地址
  preview.html                   生成物：归档里带的页面

plugins/com.mypaste.timestamp/   时间戳页面（自己的解析与格式化；同一份文档
                                 既作表面也作设置菜单页；只复制）
```

用 `bun run build:surfaces` 构建每个页面（esbuild 把 `src/main.ts` 打成完整
文档）。`scripts/build-official.py` 往 staging 目录取同样的构建，归档里永远
不会有过期的输出。

## 官方包

`com.mypaste.ferry`——跨设备同步扩展——以编译二进制而不是运行脚本交付。
它的 Go 源码在 `plugins/com.mypaste.ferry/src/`（独立 `go.mod`）；归档里只有
manifest 与构建出的 `ferry` 二进制，绝无源码树。它对话的中继服务在
`servers/mypaste-relay/`（独立 `go.mod`），是一个独立的 HTTPS 服务，不是
插件包，单独部署。Ferry 需要运行脚本白名单之外的能力（`entry.payload`、
`network.outbound`（配置的主机）、`storage.plugin`、触发器）；MyPaste 在
安装确认里逐项列出，唯一的启用开关就是全部的许可决定（宿主 D-1039）。
没有签名或可信层级可取得。

`com.mypaste.link-mime` 是最小的二进制包：runtime 读一条 `{type, text}` 调用、
解析 URL 后退出，只声明 `entity.read`，只构建宿主首个交付平台。`detect` 命令
没有 `placement`，任何菜单都不列出它；调用它的是纯表面包
`com.mypaste.link-inspector`，经注册表找到命令。类型表嵌入二进制，归档里只有
manifest 与一个可执行文件。

`com.mypaste.httpstat` 和 code-edit 一样，是有 runtime 的 UI 包：归档里有
manifest、打进脚本的页面和 `httpstat` 二进制。manifest 只声明
`entity.read` 与 `clipboard.write`——请求正是这个包的意义，所以归二进制；
条目与剪贴板仍归宿主的服务。runtime 只服务一条命令（`probe`），从调用的
`text` 读地址，把报告以 JSON 写进 `output`。

`com.mypaste.response-inspector` 形状相同，只是请求挪进了宿主：归档里有
manifest、打进脚本的页面和 `response-inspector` 二进制，manifest 声明
`entity.read`、`clipboard.write` 与只向官方包开放的 `network.inspect`。runtime
只服务一条命令（`inspect`），全部工作是把调用 `text` 里的地址规范化（`http://`
与裸主机名改成 `https://`），向宿主问一次，再把宿主的回答写进 `output`。它
从不拨号，所以 SSRF 规则与证书判定在宿主里只有一个所有者，被拒绝的地址是一句
可读的错误，而不是另一种空白页面。

`com.mypaste.sync`——S3 快照扩展——是有自己 runtime 的 UI 包：设置窗口的
「同步」菜单（`sync.panel`，顺序 50）是手写的 `panel.html`，所有动作都在编译
后的 `sync` runtime 里完成。runtime 经宿主只读的 `data.read` / `asset.read`
读取历史与资产，重建与宿主导出一致的 `.mypaste-backup` 归档，按
`MYPaste-Sync/1` 加密（PBKDF2-HMAC-SHA256 210000 次、16 字节盐、AES-256-GCM，
头部作 AAD），自己用 SigV4 签 ListObjectsV2 / PutObject / 分段 GetObject，
每次传输都经宿主的 `backup.sync` 服务。凭据、盐与口令只存在包的私有
`storage.plugin` 目录（0600），不进入页面或日志。定时触发每 15 分钟检查一次
保存的计划；失败从 15 分钟起倍增至 24 小时。两个 darwin 二进制按
`bin/<goos>/<goarch>/` 交付（宿主 D-1057），归档就是宿主未改动的
`.mypaste-backup` 格式，两边可以互相恢复。页面沿用宿主的表面令牌与圆角阶梯：
首帧按系统外观起笔，之后以宿主的 `theme` 答复为准；字段与动作行按宿主的表单
尺寸画（D-1098：30px 控件、11px 标签、不画外框），窗口变窄时从两列收成一列。
Go 源码在 `plugins/com.mypaste.sync/src/`（独立 `go.mod`）。

`com.mypaste.hosts`——设置窗口的「Hosts」页——是有自己 runtime 的菜单包。
`hosts.panel`（顺序 53）是手写的 `panel.html`，它从不直接碰文件：页面把正在
显示的条目列表交给内部命令 `hosts.request`，读取、解析与拼回 `/etc/hosts`
都在编译后的 `hosts` binary 里。它不理解的层——注释、`##` 分隔线、别的工具
写下的主机名行——保持原有字节，分组就是文件里已有的注释标题，停用的条目是同
一行被注释掉的形式；没有改动的条目按原文本输出，所以一次写入不会重排别人放的
内容。页面的左侧栏按文件顺序列出这些标题与各自的条目数：重命名分组就地改写那
行注释，删除分组连同其中的条目一起去掉标题，新建分组则先添加一条建立标题的条
目；两种改动都作为有序的分组操作随请求送达，预览与写入看到的是同一个文件。写
入前当前文件进入包的私有 `storage.plugin` 存储（保留最新五份）；基准
摘要对不上的写入会被拒绝，而不是覆盖页面打开后已被改动的文件；「恢复」写回一
份存储的版本，同时把被替换的版本也存一份。每一份备份都可以先在页面里打开看：
文件视图按时间列出全部五份，逐份经 runtime 读取（runtime 拒绝自己没列出的
键），恢复要第二次点击确认才写。写入预览与备份是同一个视图，占满整个窗口：
文件像文件一样逐行读，注释行淡出；比屏幕更长的文件滚动的就是屏幕本身，而不是
从屏幕里挖出来的一个小框。列表页的边框不动：页头、搜索行、左侧栏与页脚各守
自己的位置，只有列表卡片这一块滚动，再长的文件也不会挪动面板的其他部分。写入先试本人的权限，文件属于 root
时由一次 `osascript` 管理员授权把暂存文件拷过去，写完读回比对后才报告结果。
它声明 `storage.plugin` 用来存这些备份；另外声明 `entity.read`，因为页面把
请求作为管道文字交给命令，宿主只放行声明了它的命令——runtime 从不调用实体
服务：没有网络、没有剪贴板、没有历史。Go 源码在
`plugins/com.mypaste.hosts/src/`（独立 `go.mod`）。

`com.mypaste.hoppscotch`——设置窗口的「Hoppscotch」页——是有自己 runtime 的
菜单包：Hoppscotch 请求工作台的本机版本。菜单框是沙箱，网络请求按宿主的边界
留在 Go 里，所以页面只负责拼请求——方法、地址与查询参数行、请求头行、带内容
类型的请求体、Bearer 或 Basic 认证，以及当前环境的 `{{名称}}` 变量——交给内部
命令 `hoppscotch.call`。编译后的 `hoppscotch` binary 用 Go 自己的 HTTP 客户端
发出：只走 `http` 与 `https`，最多十次重定向，单次发送 30 秒上限，回给页面
状态、响应头、耗时、大小与最多 256 KiB 的正文；二进制响应只报告，不在页面里
渲染——图片例外，以 base64 回给页面、上限 384 KiB，整条回答仍在宿主 1 MiB 的
单行之內。`multipart/form-data` 与 `application/x-www-form-urlencoded` 正文
也是一张字段表，行尾的回形针把它改成文件行、填一条路径（`/…` 或 `~/…`）：
runtime 自己打开文件并写入分段，文件字节不经过页面桥——整张表单与单个文件
各 32 MiB，最多 200 个字段。整个工作区——集合、最近 100 次发送、环境与当前选中的环境——是一份存在
包私有 `storage.plugin` 存储里的 JSON，写入前由 runtime 校验。manifest 另声明
`entity.read`，只因宿主要求菜单页交出文本输入前必须声明它；runtime 只调用
`storage.plugin`，从不读取宿主的实体。历史保存未展开
的请求，所以环境里的值不会被复制到第二个地方；地址、请求头与正文都不写日志。
包不代理任何请求，也没有 Hoppscotch Cloud、账号、工作区或同步功能。
`hoppscotch.panel`（顺序 55）是写在 `src/panel.html`、压缩后随包发出的
`panel.html`，读取宿主的表面令牌与圆角
阶梯，因此跟随应用的浅色或深色外观与调色板；工作区按 Hoppscotch 的
方式排成树：集合与文件夹就地折叠，请求带彩色的方法标签，打开的请求用强调色
标出，侧栏搜索同时过滤集合与历史；点进搜索框只是那条发丝线变成强调色，不再叠一圈
底色或圆角框压在树上。集合、文件夹与请求都可以用指针拖动：放在某一行的
上半或下半是排到它前面或后面，放在文件夹或集合上是移进去，文件夹连同其中的请求一起
移动，Esc 取消；筛选生效时不拖动，免得落到看不见的位置。「集合」标题上的「收起 /
展开」一键折叠或展开全部集合与文件夹，按钮只反映树自己的状态：有一个收起时就显示
「展开」，全开时显示「收起」；有筛选时不可用，因为筛选总是把树画成展开的。工作区
载入时是收起的：第一帧只列集合，读者打开自己正在用的那些；新建或拖进去的内容会
自动展开。行可以先选中再移动——按住 ⌘ 点击加一行，Shift 点击选中屏幕上的一段，
行尾的勾选框不用修饰键也能选中。选中之后整批一起走：拖动任意一个选中行，整批落到
指针所在集合的根部；也可以按「移动…」在对话框里指名目标集合。文件夹连同其中的请求
一起移动；选中的集合没有可嵌套的层级，会并入目标集合，确认框会说明原集合不再保留。响应可以
留成示例，和请求一起存进工作区：
每条请求最多三个、正文按 16 KiB 截断，响应头部的选择器在实时响应与示例之间
切换。集合可以从 Postman Collection v2/v2.1 导入：文件只在页面里读，嵌套文件夹
拍平成「父 / 子」，Bearer、Basic、urlencoded 正文与查询参数落进本包的模型，
form-data、集合变量与说明文字不导入，并在结果里逐条说明。同一个对话框也接受
粘贴的 `curl` 命令：页面自己切分 shell 词，读出方法、地址、请求头、`-u`、`-d` /
`--data-urlencode`、`-G` 与 `--json`，把结果载入编辑器（没能带上的选项逐条说明），
再交给「保存」放进集合。

整个工作区也经同一个对话框出去、再回来。「导出」把一份 JSON 复制到剪贴板（菜单
页面不能写文件）：带 `mypaste.hoppscotch.workspace` 标记，含全部集合及其文件夹、
请求与响应示例、全部环境与最近 100 次发送；提示里写明各类数量与大小。「导入」
能读回这份文档（带标记或裸的已保存文档都行），按 ID 并回当前工作区：已有内容
不替换、不删除，同一份备份导入两次不会重复，只有当前没有选中环境时才采用备份里
的环境。备份留在页面自己的保存预算之内；万一超过宿主 1 MiB 的复制上限，会省略
最旧的发送历史并注明，而不是让复制失败。

`WS` 是自己的方法：runtime 打开一次 WebSocket 会话（RFC 6455，`ws` 或 `wss`，
用标准库手写的客户端），按顺序发送请求里的消息、每条之间留一小段间隔，再按页面
选择的收集窗口（1、3 或 10 秒）继续接收，随后关闭并返回整段记录——状态与握手
响应头、每帧的方向、类型、时间与大小、关闭码、字节数与如实的截断说明。它刻意是
一次性的：命令 runtime 每次调用只有一行回答，没有实时流。一次会话的上限是 50 条
消息、每条 64 KiB、合计 256 KiB，记录最多 200 帧与 128 KiB 文本，整段最多
60 秒。「代码」把同一个请求写成 cURL、Python、Go、Node.js 或 PHP；会话的示例用
websocket-client、gorilla/websocket、`ws` 与 Ratchet，cURL 只给出它真能完成的
握手。代码由页面用「发送」同一个请求形状生成。「文档」把同一个形状写成 Markdown：
范围可选当前请求、某一个集合或整个工作区，当前请求带上尚未保存的修改，另外两项读
已保存的请求。集合成为标题，带请求、文件夹与环境数；文件夹下一级，其中的请求再下
一级。每个请求一节，写明方法与地址，查询参数与请求头排成表，认证只写类型不写值
（`Authorization` 显示 `••••`），WebSocket 请求写明发送条数与收集窗口，请求体放在
按内容类型标注的围栏里，最后是至多三个响应示例。`{{名称}}` 变量按当前环境替换；
超过 128 KiB 的文档在末尾截断并注明。代码与文档都不再进对话框，而是在本页的
工作区里展开成一张内联页：页头的「代码 / 文档」切换，语言或范围选择器留在同一
行，「复制」一次复制全文，「返回」或 Esc 回到编辑器，请求仍在原处。响应同理：
「响应体 / 响应头 / 预览」三个标签，加上一个展开控件，让响应铺满整个工作区，
再按「收起」回到编辑器。文档以纯文本复制，粘到任何 Markdown 编辑器或 wiki
都能用。三处代码都上色——响应体（按内容类型或其首字符）、生成的片段（按所在
标签）与文档里的围栏（按围栏标签）——同一张词法表覆盖注释、键、字符串、数字、
关键字、字面量、变量、标签与属性，浅色与深色各一套配色；超过 120 KiB 的正文
保持素色。画出来的文档按渲染后 README 的样子排：前两级标题带一条线，引用站在
左侧的竖线上，表格有发丝边框与带底色的表头，代码块落在代码纸面上并自带一条
细边。「预览」画的是答案本身而不是它的字节：HTML 放进带内容安全策略的沙箱
框里，不允许脚本也不允许联网；图片用 runtime 回传的 base64 直接显示；JSON 展开
成可逐层折叠的树，行数有上限。不是图片的二进制、或超过预览上限的正文会说明
原因，而不是留下一张空框。发送失败是一份报告而不是一句话：响应区写明 runtime
的错误码，把消息原样保留，并列出时间、方法、地址、环境与耗时，按网络、超时、
请求构建、存储或 runtime 给出该检查什么，还有一个按钮把整份详情复制出来。
侧栏只显示整块的集合数，不再逐集合记数；每个控件与按钮共用 30px 高度，带框
按钮用于提交，文字按钮只用于在面板里移动。布局是响应式的：窄于 760px 时侧栏
变成浮在编辑器上的抽屉，由工作区头部的开关打开，点遮罩、按 Esc 或选中一条请求
就关上；请求栏换行，请求头与标签横向滚动而不把页面撑宽；窄于 560px 时操作行
各占一整行。Go 源码在 `plugins/com.mypaste.hoppscotch/src/`（独立 `go.mod`）。

`com.mypaste.mail`——设置窗口里的一个菜单页「来信」（顺序 56，`Ctrl+Alt+M`）
——是有自己 runtime 的菜单包：三栏、以读为先的表面（分类栏、
列表、信件），对着只连接一次的收件箱，账户管理是同一窗口里的一景，「概览」是分类栏
里的一个去处。`menus` 只有这一项，设置窗口标题带的其余位置留给宿主，账户不另开一页：
设置面板的「管理」、
空收件箱里的「添加邮箱」与切换邮箱弹层的「管理邮箱账户…」都进入同一景，返回或
Esc 回到收件箱并当场重读列表。这一景拥有账户列表（测试、重新授权、编辑、移除）
与表单，读信页的设置面板不会随添加 / 修改表单一起变长。页面不开任何套接字，向
内部命令 `mail.call` 要保存的账户与偏好（`load`），也要收件箱最新一页
（`sync`）、一封信的正文（`message`）、批量已读标记（`mark`）、邮箱文件夹
（`folders`）、在文件夹之间移动（`move`）与本地标记
（`local.save`）；账户那一景保存、移除、测试账户（`account.save`、
`account.remove`、`account.test`）并发起浏览器登录（`auth.begin`、
`auth.finish`）。编译后的 `mail` 二进制是唯一说 IMAP 的
东西：993 上的 TLS，连 Gmail、QQ、163、Outlook、iCloud 或自定义服务器，取头字段
与正文都用 `BODY.PEEK`；偏好里的「打开即已读」默认开着：点开一封未读的信，行、
信件徽标与「待读」的计数在点击那一刻就变，runtime 取正文时顺手
在服务器上标记；已经在缓存里的信另发一条成批的 `UID STORE +FLAGS.SILENT`，服务
器拒绝就把标记退回去。工具栏的 U 仍可随时改回去。进入一个分类时，列表取下当时
的行，整个分类停留期间都留住：读信、标星、放入稍后只让上面的计数当即变化，行不会
在指针下消失，点开的那一行留在原位并高亮，直到按 Esc 收起信件或换到别的分类。
密码——应用专用密码或服务商的授权码——
只写进扩展私有的 `storage.plugin` 文档，之后不再离开它：页面送出的是刚才输入的
值，拿到的是最多只说 `hasPassword` 的账户视图；编辑账户时 `account.test` 会复用
已保存的密码，所以那个输入框可以留空。QQ、163、iCloud 与自定义服务器只能这样
登录；Gmail 与 Outlook 还可以在浏览器里登录：`auth.begin` 打开服务商的授权页，
runtime 在本地回环端口上接下那一次重定向（Google 用 `127.0.0.1`，Microsoft 用
`localhost`），核对它自己发出的 `state`，用 PKCE S256 换取令牌，再以
`AUTHENTICATE XOAUTH2` 登录，全程没有密码被输入或保存。刷新令牌和密码一样只写在
私有文档里，访问令牌在过期前不久刷新，页面只知道 `auth`（`oauth` 或
`password`）与 `authorized`。登录成功后——回环端口接到的重定向与从表单里粘回的
地址一样——表单收起，账户列表上方留下一行常驻的说明，写明刚刚登录的是哪个地址，
账户行自己显示「浏览器登录 · 已授权」，不靠一闪而过的提示来判断结果；登录失败时
表单保持打开，显示 runtime 给出的原因，粘回的地址留在输入框里，可以直接重试。
两个客户端 ID 是公开配置而不是密文：
`oauth.config.json` 放扩展自带的注册（Gmail 的随包发布，Outlook 的照同样方式补
上），单个账户也可以贴自己的。服务商的令牌端点在换令牌时仍然索要客户端密钥的
（Google 对 2025 年 3 月以后注册的桌面客户端就是这样），随包注册也带上它——
它和 gcloud 分发的密钥一样属于公开配置，真正守住交换的是 PKCE 加回环重定向。Google 的 `https://mail.google.com/` 权限范围要求应用已通过验证——应用
还在 Testing 状态时刷新令牌只有七天，验证通过前需要每周重新登录一次。分类是
全部 / 待读 / 稍后 / 标星，
其中「稍后」「标星」是 `local.json` 里按账户与 UID 记的本地标记，
不是服务器上的文件夹，服务器上不动信件。「全部」是当前邮箱整扇已加载的窗口，也是
页面打开时的默认视角；它不带徽标——窗口大小已经写在标题带的同步说明里，搜索时
再报告自己的行数。分类栏最上面先是一组标着「全部邮箱」的去处：「概览」在前，
接着是跨邮箱的「今天已读」——覆盖全部邮箱，只有一个
邮箱时也成立；账户有两个以上时，还多一项「全部未读」：它把每个邮箱的
未读信并成一条列表，每行标出所属邮箱。分类本身跟在后面，标着「收件箱」；
账户切换器在分类栏底部，和这两组分开。

搜索平时收起来：标题带里、刷新按钮的左边只有一个搜索图标，点它（或按 `/`）
才展开搜索框。打开着某个邮箱时，它一开始只搜这个邮箱，框内的范围选择器可以
放宽到「全部邮箱」或另一个邮箱；只有一个邮箱时没有选择器。从「概览」展开的
搜索从「全部邮箱」开始。按 Esc，或在框还空着时把焦点移走，它会收回到图标；
框里有查询时保持展开。左栏底部始终只是账户切换，浏览某个邮箱不会改变
搜索的范围。输入时先用缓存窗口已经拿到的命中画出结果，可以来自范围内的任何
邮箱，每行标出所属邮箱；打字一停就去问 runtime，它用同步时那条 IMAP 连接在
范围内的每个邮箱里发 `UID SEARCH CHARSET UTF-8 TEXT`，每个邮箱取最新五十封、
总共不超过两百封，并顺手取一小段摘要。某个邮箱问不到时保留它缓存里的命中，
并在列表上方写明是哪个邮箱失败；已经重新输入过的旧查询，其答案直接丢弃。
点开别的邮箱的命中时，那个邮箱成为当前账户并读出这封信；Esc 清空搜索框，
列表回到原来那个邮箱。

「全部未读」打开时先画出缓存里的行，再按邮箱逐个
收取——和打开某个邮箱用的是同一条同步通道——进度写在标题带里；某个邮箱失败时
保留它上一次贡献的行，并在界面上指出是哪个邮箱。按 R 再收一轮。收信就留在这一景里：点开一行，那一行当场更新，页面不会跳到「待读」；
行属于别的邮箱时，那个邮箱成为当前账户，并当场按信件 id 读取这封信——右侧等的
是信本身，不是那个邮箱的整扇窗口——一次点击就填满阅读区，选中的账户与它自己的
过滤条件始终是同一条数据。读过的那一行留在原位、保持高亮，只去掉
未读标记，计数随之减少；Esc 先收起信件，再按一次才离开这一景。⌘ 或 Ctrl 点选一行进入多选，⇧ 点选从上一次选中的行补齐一段，⌘A
选中当前列表，X 选中正在读的那封；列表上方出现一条批量栏，写着选了几封，并提供
已读、未读、标星、稍后与移动，右键任意一行打开同一组动作。移动优先用它自己的
`MOVE`；没有就 `COPY` 之后只对这几封发 `UID EXPUNGE`，箱里别的标了 `\Deleted`
的信不会被顺手清掉，两种都不支持的服务器直接拒绝。文件夹名从 `LIST` 读来并按
modified UTF-7 解码，草稿、已发送、归档、垃圾箱等特殊文件夹排在前面。
「今天已读」是唯一记录时间的视角，也是唯一按设计合并全部邮箱的视角。IMAP 没有
已读时间——一封信只有标没标 `\Seen`——所以页面把 `readAt` 记在同一份
`local.json` 里：按账户与 UID 各记一个毫秒时间戳。这封信在这里变成已读时就写
下来（开着「打开即已读」点开、按 U、批量标已读）；同步时发现服务器上已读而本机
还记着未读也写下来——当前打开的邮箱，以及合并刷新逐个收取的每个邮箱都算，因为
刷新前的窗口是页面上判断改动的唯一依据。反过来，信被标回未读（按 U、批量标未
读，或同步看到别的设备改了状态）就删掉这条记录。第一次载入时就已经是已读的信
不会补记：这一视角回答的是「今天读了什么」，不是「窗口里恰好有哪些旧信」。这里
的「今天」是本机日历日；每次保存都会把更早的时间戳剪掉，所以它不会长成一份
历史，也只存时间戳，不存正文、主题或摘要。

筛选依据是本机标记，runtime 无法单独回答这一视角。`windows` 动作把每个邮箱
整扇缓存窗口——包括已读的信——交给页面，来源就是同步写入的同一份 `cache.json`，
走同一条命令通道；它不建立连接，单独成一个动作只是因为答案比未读列表大。进入
「今天已读」先画出这些窗口，再按邮箱逐个刷新，和「全部未读」完全一致，所以别的
设备上读过的信会带着本机看到它的时刻出现。所有邮箱的行并成一条，按读取时间从
新到旧排列，显示读它的时刻而不是收信时间，并标出所属邮箱、点开时就落在那个
邮箱；标回未读的信当场从列表里消失。列表只覆盖已载入的窗口，不会为凑满一天去
收取更早的信；移除邮箱时 runtime 清掉它的时间戳，页面在下一次载入账户时丢掉它
的窗口。

「概览」是分类栏里的一个去处，在分类栏开头那组（标着「全部邮箱」）里，和跨邮箱的视角同在一组、排在「全部未读」前面；
它数的是窗口而不是筛某一个邮箱，所以不是分类栏，也不再另开一个设置页签。它
只数 runtime 已经拿到的东西——每个邮箱缓存的窗口——自己从不建立连接：进入时读
`load` 取账户与窗口大小、读 `windows` 取缓存的信，按 R 也是同一件
事，所以任何数字都不花一次网络。图表下方写明了口径：这些数字是已加载的窗口，会
随着滚动列表或收取新邮件增长。收件箱总数是唯一的例外：它取各邮箱上一次选中收件箱
时服务器报告的封数，也就是列表标题带一直在显示的数字；本机从未收取过的邮箱退回自己
的窗口。页面默认落在「全部邮箱」；底部「按邮箱」一块列出每个邮箱的收件箱、未读与
今日新到，点一行就把所有数字和标题收窄到这个邮箱，块头的「全部邮箱」再收回全部。
四张摘要卡给出收件箱、未读、今日新到与近 7 天新到；两个 SVG
环分别拆分已读 / 未读与通知 / 普通；一条 CSS 柱状图按普通与通知堆叠最近 30 天的
到达量；主要发件人取窗口内最多的三位、按地址合并，标题旁注明发件人总数；一张按
星期与三小时分块的节律图覆盖近 8 周。图表只用 CSS 与 SVG，不引入图表库。「通知」仍是每封信的分类——信件
徽标与概览都会用到——但它不是分类栏；列表上方那行「全部」是当前邮箱整扇已加载的
窗口，不显示徽标（大小已经写在标题带的同步说明里）。
J K 移动，Enter 打开，U 切换已读，F 标星，S 稍后一小时、明早
9:00 或一周，`/` 按发件人与主题在已加载的页里筛选，R 重新收取，Esc 关闭设置
面板。偏好里的「自动收取」默认每 15 分钟一次，也可以选关闭或每 5、15、30、
60 分钟：
只在面板开着时按这个间隔收一次，面板收起、设置面板摊开着、正在输入、上一次还没
收完或者页面被切到后台时都跳过这一次；刷新只更新列表与计数，正在读的信不重画，
滚动与选区都不动。收取是增量的：列表窗口（发件人、主题、日期、大小、已读与
摘要）按账户存在私有目录的 `cache.json` 里，下次先问服务器现在还剩下哪些 UID，
只下载比窗口顶端新的那几封，留着的条目只刷新已读标记，被删掉的丢掉；服务器的
UIDVALIDITY 变了、窗口不够一页或者把每页封数调大时才整页重取。一次来一大批信也
整批收：两次收取之间到的信比窗口多时，最多 100 封新信全部下载，不会跳过任何一封；
未读的信即使超过设定的封数也留在窗口里，读过之后才缩回去。只有一批超过 100 封时，
更早的那些才留在服务器上，页面会写明还有多少封（`skipped`）。列表滚到底时，页面
再要一页更早的信（`older`）：runtime 从窗口最低的 UID 往下取一页、追加到同一个
窗口，最多 200 封；列表末尾写明正在载入、到底了还是没取到（可以重试）。滚出来的
深度记在 `cache.json` 的 `extra` 里，下次收取至少保留这么深，不会把读下去的内容
缩回去。读过的信连正文一起缓存：第一次打开取一次，runtime 在私有目录的 `bodies/`
下留一份副本，同一封信再打开（本次会话里，或应用重启之后）都直接回答 `cached`，
不连服务器。期限是设置里的一项（正文缓存）：关闭、7、30、90 或 365 天，默认 30
天；关掉就删掉所有副本，缩短期限会在下次保存时清掉过期的，移除邮箱则删掉这个
邮箱的副本。副本只在邮箱的 UIDVALIDITY 与读信时一致时才交出，服务器重排 UID
之后会重新读取，不会把另一封信当成它；缓存最多留 600 封或 32 MiB，先删最旧的，
都在扩展自己的私有配额里。⌘P（偏好里可以
换成别的组合键，按 Backspace 关掉）在面板里列出全部邮箱，↑↓ 或 J K 选择，
Enter、Tab 或数字键切换，Esc 取消。翻译在信件工具栏上按一封一封来：点「翻译」
（T）后每段原文下方多一行译文，原文按段经宿主的 `network.outbound` 代理发出去，
没点过的信不会发往任何地方。内置五个服务：三个无需密钥的——Google 翻译
（`translate.googleapis.com`）、MyMemory（`api.mymemory.translated.net`）与 B
站 Index-Translate（`index-translate.bilibili.com`，只做中英日互译，按
server-sent events 流式返回）——以及两个由你自己填写的，任何 OpenAI 兼容服务
（`{地址}/v1/chat/completions`）与任何 Claude 兼容服务（`{地址}/v1/messages`）。
请求路径也由你填写：网关把这一族接口放在别的前缀下（或把部署名写在路径里）时，
用「请求路径」设置给出自己的路径，留空就是这一族默认的路径；地址仍然只填
协议、主机与端口，因为宿主比较的是请求的来源，从不看路径（D-1185、D-1189）。
manifest 里都声明为目的地（兼容服务的地址由 `configuredHosts` 在设置里给出）；
设置里的「翻译服务」选首选的一个，它出错时（限流、连不上或答非所问）同一次请求
里会自动改用 Google 或 MyMemory，一个服务失灵不至于让翻译用不了，做不了目标方向
的服务（如 Index-Translate 遇到中日以外的语言）直接跳过、不去问它。兼容服务的
密钥是绑定该地址的 `secret` 设置：宿主保存并只随发往那个地址的请求加上，runtime
与页面都拿不到（D-1031、D-1185）。译文只画在页面上、不保存，收起后译文行随即消失；同一封信重画不会重复请求。信件按它自己的版式画出：runtime 把 HTML 部分读成段落、标题、列表、引用与代码
块，每段只带粗体、斜体、链接这类外观标记，样式与脚本都不过桥。信件里的图片
过桥：随信携带的那张按部件声明的类型编码，浏览器自己就是解码器，画不出就不画，
每张都以 `data:` URI 交给页面、与正文共用同一条回答的预算，放不下的那张只留 alt
文字；远端图片由页面按它的 `http(s)` 地址自己加载——本包因此声明
`surface.network`，宿主只放宽这一个菜单页的策略到
`img-src data: http: https:`，reader 也只保留 `http(s)` 地址，`javascript:`、
`file:` 等别的协议一律退回 alt 文字。页面用自己
的字体画这些块，点正文里的链接只是复制地址。带自己版式的信件则作为独立文档画在
沙箱 frame 里：浅色外观下这份文档借用页面的纸，没带背景的信读起来就是页面的一
部分，而不是压在上面的一块白板；深色外观让它留在浅色纸上（邮件客户端的做法），
并在外观切换时重画。链接另在正文下方成列，附件是一枚带
名字与大小的标签、绝不取它的字节；一封信唯一能让页面去取的就是打开时按 `<img>`
加载的远端图片。两面都不大于一个标记的图片——项目符号、分隔线、追踪像素，常带着
懒加载占位文字当 alt——就按标记本身画，不套卡片、不带说明；页面取不到的图片在
原处写明，而不是只留发件人的 alt。这一版不发送、不删除、不写草稿——对服务器的写只有切换已读标记与在文件夹之间
移动——磁盘上也不留正文：打开一封信仍然当场取一次，列表缓存只有列表画得出的
那些字段，账户文档、偏好与标星、稍后标记照旧。第二项能力
`entity.read` 是宿主允许菜单页把文本交给命令的前提；runtime 只调用
`storage.plugin`。`tests/test_mail.py` 把 manifest、页面与 runtime 钉在同一个
命令 ID、同一组动作名与同一个版本上，也把凭据承诺钉在结构体上：没有任何密码
或令牌字段过页面桥。

`com.mypaste.music`——设置窗口的「音乐」页（顺序 60，也列在 ⌘K 启动器
里）——是有自己 runtime 的菜单包。`music.panel` 是手写的 `panel.html`；
搜索、榜单、可播放地址、歌词与收藏都由编译后的 `music` binary 解析，它只经
宿主的网络代理与 manifest 声明的主机访问网易云、QQ 音乐、酷我与 GD Studio
聚合接口。平台搜索没有结果时再问一次聚合接口；平台解析不出可播放地址时用同
样方式找回那一行，页面改用实际播放的行，封面、歌词与队列都跟着走。
YesPlayMusic 插件也是一种播放源：页面检查 GitHub 仓库、列出插件会访问的
目的地，并在扩展自己的 QuickJS runtime 里执行它的 `search` / `stream` /
`lyrics` 导出；插件只经 `network.managed` 访问它为这一次调用声明的目的地。
偏好、收藏、搜索记录与已安装插件存在包的私有 `storage.plugin` 目录。binary
内嵌 QuickJS，每个平台的构建约 33 MB（已 strip），归档约 43 MB：安装前把
设置 › 扩展 › 插件包上限调到 64 MB。

`com.mypaste.colors`——设置窗口的「配色」页（顺序 56，Ctrl+Alt+C）——是有
runtime 的菜单包：页面调内部命令 `colors.request` 取当天的配色或从一种颜色
生成色阶，收藏存在 `storage.plugin` 后面。页面是手写的，原样交付。

`com.mypaste.url-tool`——设置窗口的「URL 工具」页（顺序 68，坞内和弦
Ctrl+Alt+U，也列在启动器里）——不运行进程：URL、Base64、JWT 检查与
HTML／Unicode／JSON 转换都在页面里完成，复制走宿主的 `clipboard.write`。
页面由包自己的 `scripts/build.mjs` 从 `src/panel.html` 与 `src/main.ts`
生成并提交在包根；`tests/test_url_tool.py` 会重新构建并拒绝过期的那一份。

`com.mypaste.data-settings`——设置窗口的「数据」页——是没有 runtime 的菜单
包：归档里只有 manifest 和 `data.panel`（顺序 51）指名的手写 `panel.html`。
页面只经 `settings.data` 与宿主往来；选文件、检查归档与所有写入都在宿主侧
完成。页面字节就是应用内嵌的那份，所以从扩展市场安装后它仍是随包扩展。

`com.mypaste.extract`——设置窗口的「解析」页（2.0.2）——是规则住在自己 Go
runtime 里的 UI 包：`extract.panel`（顺序 54）指名一份手写 `panel.html`，页面
向 `extract.scan` 要每一处高亮、向 `extract.templates` 读写读者自己的模板，
本身不保留匹配器。同一份文档也是包的预览表面（`surface.role: "preview"`，
forms 为 `text` 与 `link`），所以在剪切坞的预览里选中条目后也能选用本扩展：
页面收起粘贴区，改读宿主送来的 `item` 文字。宿主 2026.1124.02 起，面板
快捷键「扩展预览条目」（默认 ⌘⇧E，可在「快捷键」里改键或解绑）把选中的卡片
一步送进本预览：只有本包认领该条目时直接挂载，多个包认领才弹出列表。
第三个命令 `extract.keyinfo` 是
卡片上的快捷操作「提取关键信息」：它用已保存的模板扫描条目，再经 runtime 的
`copy` 效果请宿主把「名称：值」摘要写进剪贴板。十条内置规则分六组——手机号、
邮箱、收货地址、身份证号、银行卡号、链接、IPv4、日期、金额与验证码——加上
读者自己的模板（最多 20 个，每个最多 12 个正则字段）高亮文字并按唯一值列出
次数；验证码必须挨着它的关键词、且是 4–8 位数字，所以「验证码」后面跟着的
手机号不会被当成验证码。runtime 补上了形状本身回答不了的校验：身份证的
校验位与出生日期、银行卡的 Luhn、真实存在的日历日与 IPv4 各段，所以一长串
数字或一个不存在的日期不会被当成命中。地址识别只按收货地址共同的形状提问
（可选的省 / 市 / 区链、街道词与门牌号），它是有意的提示，不是地理编码器。
它不打开网络；值只经宿主的 `copy` 路径进入剪贴板，模板保存在包的私有目录，
随卸载删除。页面跟随宿主而不是自带一套外观：它发出
`{v: 1, type: "ready"}`，把菜单通道的 `theme` 答复（外观加上宿主的颜色与字体
令牌）当作自己的调色板，宿主给了的令牌不再另存一份推导值；控件按宿主的表单
尺寸画（D-1098：30px 的字段、按钮与动作，11px 标签），一行动作读成一家；它也
填满宿主给的画布——设置菜单画布与坞里的预览台都由宿主决定尺寸——三个面板各自
滚动，只有窗口矮到放不下工作区、或窄到排不下两列（面板改为单列）时，页面才滚动，
而不是裁掉最后一个面板。

`com.mypaste.sql`——SQL 工具包扩展（5.3.0）——是纯表面包：归档里只有
manifest 与一份 `preview.html`，不运行任何进程。manifest 的 `match` 同时是
资格门槛（`minScore: 3`）：只有正文以 SQL 语句词开头并命中一个子句或语句
短语时，这个包才出现在扩展列表里，普通散文不会再看到它。
表面还声明了这个包的默认和弦（`Ctrl+Alt+S`）：在任何地方按下它，坞会打开
并把眼前这张卡片交给这个页面；设置 › 快捷键里有对应一行，读者可以改绑或清空。
页面为 `text` 条目打开并
拥有整个工作区。扫描器为七种方言（ANSI、PostgreSQL、MySQL、SQLite、
SQL Server、Oracle PL/SQL、BigQuery）上色；解析与排版交给 sqlriver——一个
零依赖、实现 Simon Holywell《SQL Style Guide》的解析器与格式化器——由
`scripts/build-surfaces.mjs` 打进页面（MIT，见
[THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md)）。七种方言里有三种没有
自己的语法档，按 ANSI 或 PostgreSQL 档排版，但各自保留自己的高亮词表。
代码纸面上方的顶栏选择方言与目标行宽（80、100、120 列），动作也在这一条里；
美化把关键字改成大写、让子句在风格指南的「河」里右对齐，一行放不下时在
逗号处断开。编辑器右侧的问题列表
列出语法拒绝的位置，点一行就跳回对应的 token；解析不了的语句原样保留，旁边
的语句照常美化，语法不认识的语句则计为「已原样保留」而不是报错。压缩去掉
注释并把空白折叠成一行，原样保留字符串、引号标识符与 `/*+ */` 优化器提示。
长行默认在面板内自动换行，顶栏的换行开关可以关掉它改用横向滚动。页面从不
执行 SQL、不联网、也不写回条目；复制是经 `clipboard.write` 的宿主请求。
引擎（`src/dialect.ts`、`tokenize.ts`、`engine.ts`、`compress.ts`）在构建时
打进页面。归档里没有二进制，也没有 `go.mod`。

`com.mypaste.code-edit` 是组合型官方包：`kind` 为 `"ui"`，同时交付
页面与编译后的 runtime，并声明不带 `placement`、`output: ["text"]` 的内部
格式化命令。协议 v3 只让本包自己的表面看到这些命令；它们不会出现在 Cmd+K
命令面板或其他表面的注册表里。runtime 在 stdin/stdout 上使用与 v2 进程相同
的逐行 JSON 协议。格式化在编译进 runtime 的代码里完成：Go 用 `go/format`，
JSON 用 `encoding/json`，SQL 用本包自己的 `internal/sqlkit`，CSS 用按花括号
层级重排的缩进器，其余语言只整理换行与行尾空白、绝不重排缩进层级。运行时不会
在机器上查找 gofmt、rustfmt、php、python3、tidy、shfmt 或 Prettier CLI，因此
本机没有安装任何格式化工具也能用。若本机恰好有 Node，runtime 可以改用归档
自带的辅助脚本：经过审查的 `js_format.mjs` 与 CSS、YAML 用的固定版本
Prettier 3.6.2 standalone 构建（`engines/prettier/`，MIT，见
[THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md)）；没有 Node 时由内置引擎
回答。请求文本只走 stdin，从不经过 shell，runtime 也不读取自己目录以外的
任何文件。每个引擎都由本包源码编译而来：`internal/sqlkit` 是编辑器的 SQL
扫描、诊断与排版，没有任何 `replace` 或 import 指向别的扩展。SQL 工作区也
不编译它：页面自带 TypeScript 扫描器，排版则由页面内的 sqlriver 完成，
因为扩展之间不共享代码。

`com.mypaste.json` 是纯表面包（3.7.0）：归档里只有 manifest 与一份
`preview.html`，不运行任何进程。`surface.match` 同时是资格门槛
（`minScore: 2`）：只有正文以 `{` 或 `[` 开头时，编辑器才出现在扩展列表里，
也才可能成为双击默认，普通散文、CSV 等文字不再看到它。页面左侧是条目原文，
每一步结果写在右侧；两侧
是同一套面板——可编辑、带行号与语法高亮。长行默认在面板内自动换行（工具栏的
「自动换行」开关关闭后恢复横向滚动；换行的逻辑行只在首行标一次号，续行留空，
行号仍对应它命名的行）。右侧是左侧的预览：改动原文后，选中的
那一步会在短暂停顿后重新生成结果；直接在右侧动笔，它就成了自己的文档，直到再
选一次动作。两侧都会就地报错：出错的字符画上波浪线，所在行号标红，说明文字写在
面板下方；原文解析不了时，右侧保留上一份好结果。Prettier 的
standalone 构建连同 babel、estree 两个插件打进页面，美化不离开文档，也不需要
Node。Prettier 会保留源文的转义写法，所以页面自己整理：`\uXXXX` 与 `\/`
还原为字符，工具栏的「保留转义」开关则让右侧按转义写法重新生成。宿主读取表面
文档的上限是
1 MiB（宿主仓库 D-1091），构建出的页面在此
之内。粘贴 URL 参数、XML 或 YAML、压缩、转义、JSON→XML 与 JSON→TypeScript
都写入这个结果面板；「原始」面板标题行里的过滤框对条目原文
求值一个很小的
JavaScript 子集（成员访问、下标、数组方法、比较，以及以点开头的简写）。页面
没有数据库或文件访问，也不发起网络请求；复制是 `copy` 桥消息，由宿主执行。

供应链：Prettier 3.6.2 是这个包里唯一的第三方库（它早已为 code-edit 固定并随
包分发，见 [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md)）。XML 读写、YAML
子集读取、TypeScript interface 生成与表达式求值器都写在本仓库：它们各自很小，
页面在 CSP 下不能用 `eval`，引入解析库反而比被替代的代码带来更大的审查面。
求值器有自己的词法分析与语法分析，只放行具名的数组与字符串方法，拒绝
`__proto__`/`constructor` 一类键，并在固定步数后停止。

本地构建官方包：

```sh
python3 scripts/build-official.py
python3 scripts/build-official.py --only com.mypaste.ferry
```

一步完成构建、测试与发布用 `sh scripts/release.sh`
（见[发布](#发布)）。

构建是确定性的——固定的 Go flags、固定的 zip 时间戳、每包一个入口——同一
份源码产出同一个归档与同一个 SHA-256 供审查。feed 带这个摘要；它不带签名，
MyPaste 遇到旧 feed 里的签名会忽略。

官方二进制为 macOS arm64 构建（`CGO_ENABLED=0`、`-trimpath`），与应用的
首发平台一致；声明了 `targets` 列表的包对列出的每个平台按同样方式构建。
应用交付更多平台时，再把目标加进 `scripts/official_packages.py`。

## 构建

要求：打包脚本需要 Bun 1.2+ 与 Python 3.11+；官方包需要 Go 1.27+。

```sh
bun install                                                # esbuild + tsc
bun run test                                               # Python 测试
bun run typecheck                                          # 每个包的 TS
bun run build:surfaces                                     # 每个表面页面
node plugins/com.mypaste.url-tool/scripts/build.mjs        # url-tool 的菜单页
bun run build                                              # 脚本包
python3 scripts/build-official.py                          # 官方包
sh scripts/release.sh                                      # 构建、测试、发布
```

`dist/` 里每个包有一个 ZIP 根的 `.mypaste-plugin`。归档根必须是
`mypaste.plugin.json` 加入口脚本；表面包则是 manifest 加 `surface.entry`
声明的那个页面。

## 发布

没有签名密钥：安装就是信任决定，MyPaste 授予安装确认里列出的能力，直到
扩展被停用（宿主 D-1039）。发布只有一条命令：

```sh
sh scripts/release.sh
```

它构建官方包、对着 feed 跑 `bun run test`、把 `dist/` 折进当前提交、
快进 `main`，先推 `origin`（私人的工作仓库），再把同一个提交推到 `public`
（`mypaste/mypaste-code-extensions`）。加 `--no-push` 可以停在发布之前。
MyPaste 读的市场 feed 仍是
`https://raw.githubusercontent.com/mypaste/mypaste-extensions-catalog/main/index.json`，
由 `sh scripts/publish-catalog.sh` 从 `dist/` 发布：只把点名的包合并进 feed
索引，不会把任何条目降级。

脚本要求工作树干净且所在分支从 `main` 派生，否则拒绝启动。它在第一个失败
处停下：测试失败会把重建出的 `dist/` 留在树里，但什么都不提交、不推送。
先提交包、页面与 manifest 的改动：脚本会 amend 当前提交，使其成为发布提交。
表面包与所有其他包一样，仍需宿主的安装确认才能运行。

## 本地安装

1. 打开 MyPaste Go -> 偏好设置 -> 扩展 -> 第三方。
2. 二选一：
   - 「导入整个文件夹…」并选择仓库根。MyPaste 递归发现 `dist/` 里的包并
     逐一安装。
   - 「安装 / 更新插件…」并选择一个 `.mypaste-plugin` 文件。
3. 刷新列表，只授予每个包声明的能力，然后在剪贴板命令面板里使用命令。
4. 语法高亮：在 code-edit 或 code-card 表面里打开代码条目，各自用自己的
   分词器渲染。

文件夹导入接受嵌套的包目录，跳过隐藏目录、`node_modules` 与 `.git`，
忽略符号链接，并逐包报告结果。部分失败不回滚已成功安装的包。

## 格式化依赖

独立的能力包（`mypaste.format-*`）使用用户已安装的工具，依赖缺失时返回
可见、可操作的错误。当前适配器：

- JSON：Python 标准库 `json`
- JavaScript / TypeScript / HTML：`node` 加本地、经审查的格式化代码
- PHP：`php`（语法感知的 token 格式化，无网络安装）
- Python：`python3` 加本地格式化模块
- Go：`gofmt`
- Rust：`rustfmt`

组合包 `com.mypaste.code-edit` 不依赖其中任何一项：格式化编译在它自己的
runtime 里，Node 只是让它启用归档内自带的辅助脚本（见上）。所有格式化器
从 stdin 读一个 JSON 请求，返回纯文本。它们从不执行被格式化的
代码。发布新版本前，跑一遍语言夹具与归档校验器。

## 安全模型

- 高亮返回 token；从不返回 HTML。
- MyPaste 在宿主边界再次校验实体形态与 token 类型白名单、token 数量与总字节。
- 格式化失败保留原文；不完整的输出被拒绝。
- 本仓库没有脚本包申请网络、文件或进程能力。官方同步包申请
  `network.outbound`（HTTPS、配置的主机）与 `storage.plugin`；MyPaste 在
  安装对话框里逐项展示。
- 响应头与证书扩展是唯一目的地来自用户的包：它申请 `network.inspect`，只有
  宿主执行，只对已解析并校验过的 HTTPS 地址发起请求（公网主机与本机、内网
  都可以），回答里只有响应头与证书摘要，永远没有正文（宿主 D-1137、D-1169）。
- 应用的插件能力列表是授予上限，不是操作系统级沙箱。

提交进仓库的 `dist/` 目录就是 MyPaste 读取的固定 raw-GitHub feed：

```text
dist/
  index.json
  mypaste.format-go-3.0.0.mypaste-plugin
  mypaste.format-go-3.0.0.mypaste-plugin.sha256
  ...
```

`index.json` 是确定性生成的：`scripts/package.py` 写脚本包条目并沿用官方
条目，`scripts/build-official.py` 写（或刷新）官方条目。每个条目列出包的
ID、显示名、版本、类型、描述、归档文件名、SHA-256 与运行协议，且每个条目都带
自己包的 `repository` 地址
（`https://github.com/mypaste/<plugin-id>`，由 `scripts/index_metadata.py`
按包 ID 生成并校验），市场详情页靠它链接回源码。feed 不带
签名（D-1039）。`repository` 只存在于索引里，从不进包 manifest：宿主对
manifest 严格校验，旧宿主不认识的 manifest 字段会让整个包在那里判为无效。
同理，宿主忽略索引里它不认识的字段——旧 MyPaste 只是不显示仓库链接。

| 字段 | 必填 | 含义 |
| --- | --- | --- |
| `id` | 是 | 宿主安装该插件所用的插件 ID。 |
| `name` | 是 | 显示名。 |
| `version` | 是 | 包版本。 |
| `kind` | 是 | `ui` 或 `command`，与包的形态一致。 |
| `description` | 是 | 一行描述。 |
| `fileName` | 是 | `dist/` 内的归档名。 |
| `sha256` | 是 | 归档摘要，宿主安装前校验。 |
| `runtimeProtocol` | 是 | 包使用的运行协议（`2`；无运行时的包为 `0`）。 |
| `repository` | 否 | 项目地址，HTTPS，显示在市场详情页。宿主只在自己持有的这份索引里按插件 ID 解析出地址后才打开它——页面永远不提供 URL。 |

应用只抓取
`https://raw.githubusercontent.com/zhanghuid/mypaste-code-extensions/main/dist/index.json`，
然后在这个固定目录里解析包；它从不接受页面给的 URL 或文件系统路径。每次
包改动后提交 `dist/`，并用仓库的 annotated tag 发布。

参见 [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) 与
[../mypaste-go/docs/PLUGINS.md](../mypaste-go/docs/PLUGINS.md)。

## 许可证

MIT，见 [LICENSE](LICENSE)。各工具链依赖仍归其自身许可所有；独立格式化
适配器调用本地安装的工具，不重新分发它们；唯一随包分发的是 code-edit 内
固定版本的 Prettier 构建，以及打进 json 页面的同一构建，见上。
