# 发版说明

每个版本的说明写在 `releases/vX.Y.Z.md`。发版工作流要求该文件存在并通过
`tools/check_release_notes.py`，否则不发布；GitHub Release 以它开头，其后是工作流
自动生成的容器镜像和对应源码两节。

[English](README.md)

## 写法

- 改变了用户可观察行为的提交，在同一提交里向 `releases/next.md` 添加一行。
  重构、测试、CI，以及不改变行为的上游评审记录不用写。
- 发版时在版本号提交中把 `next.md` 改名为 `vX.Y.Z.md` 并补全，再放一个空的
  `next.md`。
- 用英文，一条改动一个条目，写给运行服务的人看：说明他们会看到什么，点名涉及的
  URL 参数、状态码、响应头或 `IXOSS_*` 变量。不是提交标题列表。
- 只就本版本身陈述；不链接可能被删除的内容。
- 不得包含密钥、内部主机地址或本机路径。

## 格式

只用二级标题，顺序固定。不写一级标题，Release 本身已有标题。

| 章节 | 是否必须 | 内容 |
|---|---|---|
| `## Highlights` | 必须 | 一到三句话说明为什么要升级 |
| `## Breaking changes` | 必须 | 每个不兼容变更及应对办法；没有写 `None.` |
| `## Added` | 有则写 | 新行为、参数、端点、变量 |
| `## Changed` | 有则写 | 兼容的行为或默认值调整 |
| `## Fixed` | 有则写 | 按故障现象描述修复 |
| `## Security` | 有则写 | 安全修复和组件更新，附公告或版本号 |
| `## Upgrade notes` | 必须 | 现有部署要做的事（缓存、配置、URL）；没有写 `None.` |

除 `Highlights` 外各节只写条目，唯一例外是单独的 `None.`。可选章节没有内容就整节
删掉。“不兼容”以项目版本号约定为准：URL 语法、HTTP 响应、`IXOSS_*` 变量及默认值、
`ixoss` 命令。主版本为 0 时，不兼容变更提升次版本号。

## 检查

```sh
python3 tools/check_release_notes.py releases/v0.3.0.md
python3 tools/check_release_notes.py --draft releases/next.md
```
