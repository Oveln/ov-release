# ov-release

用 Go、SQLite 和 React + shadcn/ui 管理资源、版本和变体。每个资源有独立的标识、发布令牌和历史记录。同版可按平台或用途发布多个变体，分别保存外部下载地址、可选分块清单、大小、SHA-256 和发布时间。资源内容由发布方托管，ov-release 只保存元数据并返回跳转。

管理后台在宽屏下将资源列表与发布表单、历史记录并排显示，在窄屏下使用资源选择器。新数据库只有管理员账号，不预置资源或版本。

## Docker 部署

`main` 更新时，[镜像工作流](.github/workflows/image.yml) 先执行 Go vet、race 测试及前端构建，再用 Buildx 发布 Linux amd64 和 arm64 的 `scratch` 镜像。只有发布任务向 `GITHUB_TOKEN` 申请 `packages: write`，源码读取使用 `contents: read`。镜像标签为 `ghcr.io/oveln/ov-release:latest` 和 `ghcr.io/oveln/ov-release:<完整提交 SHA>`。首次发布后，包所有者需在 GitHub Packages 的 Package settings 中确认可见性为 Public。可用 `docker pull ghcr.io/oveln/ov-release:latest` 拉取，用 Actions 摘要里的 `ghcr.io/oveln/ov-release@sha256:…` 固定部署版本。

在 Linux 主机上使用 Docker Compose v2 或更高版本，以下命令在仓库根目录执行。首次启动时创建独立的密码文件，妥善保管。示例使用普通的 rootful Docker，容器以 `65532:65532` 运行，宿主机上的密码目录仅 root 可进入。

```bash
sudo install -d -m 0700 -o root -g root secrets
sudo sh -ec 'umask 077; set -C; openssl rand -hex 32 > secrets/admin_password; chgrp 65532 secrets/admin_password; chmod 0440 secrets/admin_password'
REVISION=$(git rev-parse HEAD)
sudo env REVISION="$REVISION" docker compose build
sudo env REVISION="$REVISION" docker compose up -d --no-build
curl -fsS http://127.0.0.1:18080/ -o /dev/null
```

使用预构建镜像时，选择已发布的提交，将 `docker compose build` 那一行替换为以下两行，再按上面的命令启动。

```bash
sudo docker pull "ghcr.io/oveln/ov-release:$REVISION"
sudo docker tag "ghcr.io/oveln/ov-release:$REVISION" "ov-release:$REVISION"
```

镜像标记为 `ov-release:<提交 SHA>`，未指定 `REVISION` 时标签默认为 `local`。后续命令需使用同一标签和 Compose 项目名。多阶段构建在 Node 和 Go 镜像内完成，最终 `scratch` 镜像只包含静态二进制、前端构建产物及空的数据目录。SQLite 文件 `/data/db/release.db` 保存在命名卷 `data`，容器的其余文件系统只读。

默认只发布到宿主机 `127.0.0.1:18080`，可用 `RELEASE_PORT` 调整端口。让同机反向代理在 HTTPS 域名下转发全部路径并保留 `Host`。例如，在宿主机 Caddy 的配置中增加独立站点，将域名换为实际名称，验证配置后重载。

```caddyfile
release.example.org {
    reverse_proxy 127.0.0.1:18080
}
```

以 `admin` 和密码文件中的值登录。Compose 默认启用 `COOKIE_SECURE=true`，仅在本机 HTTP 开发时可临时设为 `false`。容器通过 `ADMIN_PASSWORD_FILE` 读取密码，不能同时设置 `ADMIN_PASSWORD`。初始化完成后，以数据库中的哈希为准，更改文件不会重置密码。

升级前备份 SQLite 数据库并保留旧镜像。停止服务可运行 `sudo docker compose down`，保留命名卷，不要加 `-v`。回滚时切回原 Compose 配置并运行 `sudo env REVISION=旧提交SHA docker compose up -d --no-build`（将占位符替换为已有标签）。若旧版本与当前数据库结构不兼容，先停服并按文末说明恢复备份。

## 本地运行

使用 Go 1.26、Node.js 22.12+ 和 npm。在仓库根目录执行以下命令。示例使用 Bash，从终端隐藏输入一次初始化密码。

```bash
npm --prefix web ci
npm --prefix web run build
mkdir -p .local
go build -o .local/ov-release ./cmd/server
read -rsp '首次运行的 admin 密码: ' ADMIN_PASSWORD
echo
ADMIN_PASSWORD="$ADMIN_PASSWORD" .local/ov-release
unset ADMIN_PASSWORD
```

打开 `http://127.0.0.1:8080`，以 `admin` 登录。首次运行需要自选 16–72 字节的强随机密码。后续从仓库根目录运行 `.local/ov-release` 即可，重新设置环境变量不会重置已有密码。开发时可另开 `npm --prefix web run dev`，Vite 将 `/api` 和 `/r/` 转发到本机 8080。用 `go test -race ./...` 和 `go vet ./...` 验证后端。

- `DATABASE_PATH` 默认为 `data/release.db`。SQLite 存储密码的 bcrypt 哈希与随机发布令牌的 SHA-256 摘要。会话仅在进程内保存，12 小时到期，重启后需重新登录。
- `LISTEN_ADDR` 默认为 `127.0.0.1:8080`。本机开发默认使用 HTTP。通过 HTTPS 访问时设置 `COOKIE_SECURE=true`，管理后台和 API 保持同源。
- 在后台新建资源，填写名称和标识。标识匹配 `[a-z0-9][a-z0-9-]{0,63}`。发布新版时填写版本、序号、变体和下载地址。展开历史版本可查看各变体详情、清单、下载与分块链接，添加变体时版本和序号已锁定。选择清单变体可复制对应的最新清单地址。

## 客户端

下列接口公开读取。以资源 `city-data` 和版本 `v1.2.0+build.3` 为例。四条路径均可追加 `?variant=windows-x64`。省略参数只查询 `default`，变体不存在或已撤回时不会改用其他变体。版本和变体分别编码，例如 `+` 写成 `%2B`。

| GET 路径 | 成功结果 |
| --- | --- |
| `/r/city-data/latest` | `200`，返回该变体可用的最大序号版本清单 |
| `/r/city-data/versions/v1.2.0%2Bbuild.3` | `200`，返回指定版本的清单 |
| `/r/city-data/download/v1.2.0%2Bbuild.3` | `301`，`Location` 是该版本的完整 HTTPS 下载地址 |
| `/r/city-data/blockmap/v1.2.0%2Bbuild.3` | `301`，`Location` 是该版本的 HTTPS 分块清单地址 |

两种版本清单使用相同的 JSON 结构。`published_at` 为变体的 UTC 发布时间。`download.size` 和 `download.sha256` 可独立省略，未配置分块清单时省略整个 `blockmap`。两个 `url` 均为已编码的同源根相对路径，固定到本次查到的版本和变体。`default` 的链接沿用无查询串的格式。以下为请求 `/r/city-data/latest?variant=windows-x64` 的示例。

```json
{
  "version": "v1.2.0+build.3",
  "variant": "windows-x64",
  "published_at": "2026-12-14T03:04:05Z",
  "download": {
    "url": "/r/city-data/download/v1.2.0%2Bbuild.3?variant=windows-x64",
    "size": 3,
    "sha256": "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"
  },
  "blockmap": {"url": "/r/city-data/blockmap/v1.2.0%2Bbuild.3?variant=windows-x64"}
}
```

清单返回 `Cache-Control: no-cache` 和每个变体独立的 `ETag`。客户端按完整 URL 保存清单，下次将带引号的标签原样放入 `If-None-Match`。清单未变时返回 `304` 和同一标签，无响应体。最新版本改变时，携带上一版标签请求 `latest` 会得到新清单和新标签。撤回后 `latest` 回到同一变体剩余最高序号，若无可用版本则返回 `404`。指定版本已撤回或不存在时，即使携带旧标签也会返回 `404`，此时丢弃该缓存。

```js
async function releaseLinks(origin, slug, version, variant = 'default') {
  const root = `/r/${encodeURIComponent(slug)}`
  const path = version === undefined ? 'latest' : `versions/${encodeURIComponent(version)}`
  const url = new URL(`${root}/${path}`, origin)
  url.searchParams.set('variant', variant)
  const response = await fetch(url, { cache: 'no-cache' })
  if (!response.ok) throw new Error(`查询版本失败 HTTP ${response.status}`)
  const manifest = await response.json()
  return {
    ...manifest,
    download: { ...manifest.download, url: new URL(manifest.download.url, origin).href },
    blockmap: manifest.blockmap && { url: new URL(manifest.blockmap.url, origin).href },
  }
}
```

两个跳转均为 `301`，返回 `Cache-Control: no-store`，无响应体。`Location` 保留原始查询参数。资源或指定版本缺失、已撤回时返回 `404` 且无 `Location`。未配置分块清单时 `blockmap` 也返回 `404`，客户端可回退到同版本 `download`。完整下载也返回 `404` 时应停止该版本下载，按需重新查 `latest`。撤回仅阻止后续跳转，已经获得的外部链接和客户端缓存需另行处理。

发布方负责生成和托管分块清单，并与客户端约定分块格式、校验方式和差分算法。用浏览器跨域读取外部内容时，外部存储还需允许该来源。升级前请备份数据库。首次启动会在一个 SQLite 事务中将旧记录迁到各版本的 `default` 变体，保留发布时间、元数据、整版撤回状态、管理员和资源令牌。缺少可选列的旧库也可升级。失败时事务回滚，旧程序回退时请恢复升级前备份。

兼容接口 `/api/v1/resources/{slug}/latest` 仍只返回 `{"version":"v1.2.0+build.3"}`，同前缀下的 `download/{version}` 和 `blockmap/{version}` 继续提供相同跳转。三个旧接口均保持 `Cache-Control: no-store`，支持同样的可选 `variant` 查询参数。

## 授权发布

在所选资源下生成令牌，复制到安全位置。令牌仅显示一次，只能发布该资源，无法管理或撤回版本。轮换或停用后旧令牌立即失效。`POST /api/v1/resources/{slug}/releases` 使用 `Authorization: Bearer <token>` 与 `Content-Type: application/json`。

```json
{
  "version": "v1.2.0+build.3",
  "sequence": 42,
  "variant": "windows-x64",
  "download_url": "https://cdn.example.org/city-data/v1.2.0+build.3/windows-x64/full",
  "size": 3,
  "sha256": "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad",
  "blockmap_url": "https://cdn.example.org/city-data/v1.2.0+build.3/windows-x64/blocks"
}
```

- 版本区分大小写，匹配 `[A-Za-z0-9][A-Za-z0-9._+-]{0,127}`。`sequence` 是 `1` 至 `9007199254740991` 的整数。同一资源内版本与序号一一对应。各变体按自身有效的最大序号确定最新版，允许低序号迟到，版本文本不参与排序。
- `variant` 省略时为 `default`，显式提供时须匹配 `[A-Za-z0-9][A-Za-z0-9._+-]{0,63}`，区分大小写。同资源共用一个发布令牌。同一版本的多个变体用相同序号分别提交，可并发发布。例如序号 42 只有 Windows、41 只有 Linux 时，两者最新分别是 42 和 41。如果没有 `default`，不带参数读取会得到 `404`。
- 地址须为可公开读取的 HTTPS 链接，最长 4096 字节，不带用户信息、空格、反斜线或片段。`blockmap_url` 可省略或留空。地址会原样保存并公开跳转，请勿携带密钥或短期访问凭据。应确保同一版本的外部内容稳定不变。
- 可选 `size` 是完整文件的字节数，取值为 `0` 至 `9007199254740991` 的 JSON 整数，`0` 表示空文件。可选 `sha256` 是完整文件的 64 位十六进制 SHA-256，接受大小写，统一保存为小写。示例对应内容为 `abc` 的三字节文件。服务只校验格式，客户端应按发布方提供的信息校验文件。
- 新增变体返回 `201`。同一资源、版本、变体的有效记录以相同序号、两个地址、字节数和摘要重试返回 `200`，保留原发布时间。版本或序号冲突、变更已有变体的地址或元数据、重发已撤回记录均返回 `409`。参数错误返回 `400`，令牌错误返回 `401`。
- 管理员在后台撤回变体后，该变体永久停用，仍可在同版添加其他新变体。撤回整版会停用该版全部变体并禁止追加。两种操作均保留历史以及版本与序号的绑定。修订已发布内容请使用新版本与新序号。

## GitHub Actions

把 `.github/workflows/publish-resource.yml` 和 `docs/on-tag.yml` 都放到资源仓库的 `.github/workflows/` 下。配置 Actions Secrets `OV_RELEASE_URL`（可从 runner 访问的 HTTPS 服务根地址）及 `OV_RELEASE_TOKEN`（该资源的发布令牌）。限制发布标签的创建权限。

编辑 `on-tag.yml` 中的资源标识、标签过滤和实际托管地址。无需差分下载时删除 `blockmap_url` 行。Actions 的 `size` 和 `sha256` 都是可选字符串，留空时省略对应 JSON 字段。`size: '0'` 会提交数字 `0`。示例假定推送标签前内容已可用。若由同一工作流上传，请给 `publish` 添加 `needs` 等待上传完成，可将 `size` 和 `sha256` 分别设为 `${{ needs.upload.outputs.size }}` 和 `${{ needs.upload.outputs.sha256 }}`，由 `upload` 输出实际文件信息。

矩阵示例用 `matrix.variant` 并行发布 `default`、`windows-x64`、`linux-arm64` 和 `macos-arm64`，每个变体使用独立的文件路径。同一工作流的 `github.run_number` 为所有变体提供相同序号，重跑同一次运行时保持不变。单文件可移除 `strategy` 和 `with.variant`，同时去掉地址里的矩阵引用。多个工作流或手动混合发布时应统一分配序号。若标签版本顺序与触发顺序不同，改用发布方预先分配的序号。

## 备份与恢复

用 `sqlite3 data/release.db ".backup 'release-backup.db'"` 创建一致快照，按实际 `DATABASE_PATH` 调整路径。限制备份访问。使用 `sqlite3 release-backup.db 'PRAGMA integrity_check'` 确认结果为 `ok`。恢复时停止本地进程、保留原库，将快照复制到新的数据库路径，指定 `DATABASE_PATH` 启动并核对历史和跳转。恢复会回退令牌及撤回状态，需要核对并按需轮换令牌或重新撤回。

Docker 部署可在宿主机通过 `sudo docker compose volumes` 确认数据卷名称，再用 `sudo docker volume inspect --format '{{.Mountpoint}}' 卷名` 查找目录。数据库位于该目录下的 `db/release.db`，恢复时确保目录和文件仍允许 UID 65532 读写。

## 许可证

本项目采用 [MIT 许可证](LICENSE)。
