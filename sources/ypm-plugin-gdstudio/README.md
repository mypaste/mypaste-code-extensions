# GD 音乐台音源

MyPaste 音乐播放器的 YesPlayMusic 音源插件。搜索、播放地址与歌词都来自
[GD Studio 的在线音乐接口](https://music-api.gdstudio.xyz/api.php)：一个
`api.php` 按 `types` 回答 `search`、`url`、`lyric` 与 `pic`，平台由插件设置
里的「平台」决定。

## 安装

在 MyPaste 的音乐页打开「音源 › 插件市场」，或直接填：

```
https://github.com/mypaste/ypm-plugin-gdstudio
```

安装时列出的网络目的地只有一个：`music-api.gdstudio.xyz`。

## 设置

| 键 | 说明 |
| --- | --- |
| 平台 | `netease`（默认）、`tencent`、`joox`、`bilibili`；接口方随时开关 |
| 音质 | 跟随播放器、128k、320k、FLAC、Hi-Res；对应接口的 `br` 128 / 320 / 740 / 999 |

## 说明

- 接口限流约五分钟五十次请求，搜索结果不带封面：每首歌一张封面会把一次
  搜索变成三十次请求。哔哩哔哩的结果自带图片地址，会直接显示。
- 播放地址与歌词常常是同一首歌编号，插件把两个编号都放进结果行的 `id`，
  点播放和读歌词时再取出来。
- 插件只读接口，不写任何本地状态。

## 致谢

接口与曲库来自 [GD 音乐台](https://music.gdstudio.xyz)，按其
CC BY-NC 4.0 许可用于个人学习；插件本身由 MyPaste 维护。
