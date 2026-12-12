# ROI 发版指南（跟随 Rainbond 发版）

每次 Rainbond 发布新版本后，roi 需要随之更新默认安装版本并发布新的二进制
（`https://get.rainbond.com/roi/roi-amd64`、`roi-arm64`）。

## 版本号唯一来源

默认 Rainbond 版本只在一处定义：`pkg/version/version.go` 的 `RainbondVersion`。

- `Makefile` 的 `RBD_VERSION` 默认值、`package-scripts/release.sh` 与
  `package-scripts/package-rainbond-images-multiarch.sh` 的默认 `VERSION` 都从该文件读取；
  显式传入 `RBD_VERSION=` / `VERSION=` 仍可覆盖。
- 测试通过 `version.RainbondVersion` 与 `version.NormalizeRainbondArtifactVersion` 引用，不再写死版本号。
- `cluster.yaml` 示例中的 `rainbond.version` 是唯一一处需要同步的文本，由 bump 脚本维护。

## 本地改版本

```bash
scripts/bump-rainbond-version.sh v6.9.12-release        # 更新并运行 make check
scripts/bump-rainbond-version.sh v6.9.12-release --skip-check
```

脚本校验格式 `vX.Y.Z-release`，更新 `pkg/version/version.go` 与 `cluster.yaml`，然后运行 `make check`。

## 自动发版（GitHub Actions）

正常情况下由 goodrain/rainbond 的 `release-publish` 在审批 2 之后自动触发（仓库变量 `RELEASE_ROI=true`），
并跟踪到结束；需要单独补发时，Actions → `release-from-rainbond` → Run workflow，输入 `tag`（如 `v6.9.12-release`）。

1. 校验 tag → 在干净的被触发提交（`${{ github.sha }}`）上执行 `make check` → 通过 `RBD_VERSION="$TAG"` 构建 linux amd64/arm64（`CGO_ENABLED=0`、`-trimpath`、完整 40 位 `GitCommit`、`vcs.modified=false`），并校验 `go version -m` buildinfo 与内嵌版本。
2. 上传前校验：目标 key 在 TOS 上的当前内容必须与对应公开地址返回的内容一致（不存在且公开地址 404 视为新对象）。
3. 用 tosutil 上传；回读公开地址，校验内容与上传文件一致、内嵌版本等于 tag（amd64 还会执行 `roi version`）。
4. 校验通过后，在独立目录检出 `main`，运行 `bump-rainbond-version.sh` 并用工作流自带的令牌将 `feat: release <tag>` 提交推送到 `main`。

以上全部在同一个 job 里完成，二进制不经过 Actions artifact：组织私有仓库的 artifact 存储额度很小，用满后上传会失败。

### 需要配置（仓库级：Settings → Secrets and variables → Actions）

goodrain 组织是免费版，私有仓库不能给 environment 设审批人，所以这里不单独审批：
审批由 rainbond 的 release-publish（审批 2）把关。有本仓库写权限的人也能手动运行它。

Variables（`vars`，不含密钥，也不写进仓库）：

| 名称 | 说明 |
| --- | --- |
| `TOS_BUCKET` | 目标桶名 |
| `TOS_ENDPOINT` | TOS endpoint |
| `TOS_REGION` | TOS region |
| `ROI_TOS_KEY_AMD64` / `ROI_TOS_KEY_ARM64` | 对象 key（如 `roi/roi-amd64`） |
| `ROI_PUBLIC_URL_AMD64` / `ROI_PUBLIC_URL_ARM64` | 对应的公开下载地址 |
| `TOSUTIL_URL` | tosutil 下载地址 |
| `TOSUTIL_SHA256` | tosutil 的 sha256，下载后校验 |

Secrets：

| 名称 | 说明 |
| --- | --- |
| `TOS_ACCESS_KEY` / `TOS_SECRET_KEY` | 仅具备上述对象写权限的凭据 |

### 注意

- 公开地址若经 CDN，刚上传过的对象可能因缓存导致上传前校验不一致，等缓存刷新后重跑即可。
- 手工路径 `make build-all-push` 仍可用，但推荐走工作流以获得校验。
