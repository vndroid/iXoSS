# 在自己的机器上跑回归

[English](README.md)

iXoSS 通过 cgo 链接 libvips，所以构建和测试都需要 libvips 头文件。`run.sh`
会把当前工作区（包括未提交的改动）复制到一台装有 Docker 的机器上，用和
GitHub CI（`ci.yml` 和 `govulncheck.yml`）相同的镜像跑相同的任务。你自己的
机器只需要 ssh 和 rsync。

本仓库分支开的 PR 会跳过 GitHub CI 的检查任务。推送前请先跑一遍。

## 环境要求

**你的机器**（macOS 或 Linux）

- `ssh` 和 `rsync`（macOS 自带的 openrsync 可以用）
- `python3`，可选：用于 imgproxy 源码锁检查。没有 python3 时这项检查会跳过并
  给出提示，CI 仍会运行它。

**测试机**（Linux，x86_64 或 arm64）

- Docker，ssh 用户无需 `sudo` 就能使用（已加入 `docker` 组）
- `rsync`
- `python3`，可选：Go 镜像不是最新补丁版本时给出警告。没有 python3 时跳过这项
  检查并给出提示，CI 仍会运行它。
- 你的机器能用密钥免密 ssh 登录
- 能访问外网：要拉取 `golang:1.27-alpine3.24`、Alpine 软件包、Go 模块和 Go
  漏洞库
- 磁盘：需要几 GB。第一次运行要从 `packaging/` 编译 libvips 和
  harfbuzz（Dockerfile 的 `build` 阶段），耗时很长；之后有 Docker 层缓存，
  只要 `packaging/` 没变就会快很多。

测试机也可以是你自己的电脑：开了 sshd 就传 `localhost`，或者按下面“不用 ssh”
一节直接运行 `remote.sh`。

## 用法

```sh
deploy/regression/run.sh 192.0.2.10
deploy/regression/run.sh user@192.0.2.10
deploy/regression/run.sh -p 2222 -d work/ixoss my-ssh-alias
```

全部通过时输出 `REGRESSION OK`；有任何一项失败都会以非零状态退出。

| 选项 | 含义 |
|---|---|
| `-d DIR` | 测试机上的工作目录，相对于用户主目录（默认 `ixoss-regression`） |
| `-p PORT` | ssh 端口 |
| `--no-vuln` | 跳过 `govulncheck` |
| `--no-local` | 跳过本机的 python3 检查 |
| `--keep` | 结束后保留测试机上的 `DIR` 和 `ixoss-ci:build` 镜像 |

## 检查内容

本机：`tools/audit_imgproxy.py` 和 `tools/` 下的测试。

测试机：每个 CI job 各用一个一次性容器，源码只读挂载：

| CI job | 镜像 | 检查 |
|---|---|---|
| `tidy` | `golang:1.27-alpine3.24` | gofmt、`go mod tidy -diff` |
| `alpine` | Dockerfile 的 `build` 阶段（`ixoss-ci:build`） | `go build`、`go vet`、staticcheck、`go test ./...`、针对原生 ICO/BMP 解码器的 AddressSanitizer 测试 |
| `govulncheck` | `golang:1.27-alpine3.24` 加 Alpine 的 `vips-dev` | `govulncheck ./...` |

`remote.sh` 是照着 workflow 手工对齐的，workflow 改了要同步修改它。

## 清理

运行结束后（无论成功还是失败），`run.sh` 会删除测试机上的 `DIR`（同步过去的
源码和 Go 缓存）以及 `ixoss-ci:build` 镜像。加 `--keep` 则两者都保留，下次
运行可以复用 Go 缓存。

Docker 的构建缓存和拉取的基础镜像（`alpine:3.24`、`golang:1.27-alpine3.24`）
在两种情况下都会保留：其他项目可能也在用，而且有了构建缓存，下次就不用重新
编译原生库。需要腾空间时可以运行 `docker builder prune`。

## 不用 ssh

在装有 Docker 的 Linux 机器上，可以直接对一个检出的仓库运行容器部分：

```sh
sh deploy/regression/remote.sh . ~/.cache/ixoss-regression
sh deploy/regression/remote.sh . ~/.cache/ixoss-regression novuln         # 跳过 govulncheck
sh deploy/regression/remote.sh . ~/.cache/ixoss-regression vuln clean     # 结束后删除镜像
```

## 安全

测试机会在 Docker 里执行你同步过去的代码。请使用自己的机器，也不要用它测试
来源不可信的 PR，这类 PR 交给 GitHub 的 runner 测试。
