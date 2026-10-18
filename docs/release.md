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

Actions → `release-from-rainbond` → Run workflow，输入 `tag`（如 `v6.9.12-release`）。

1. 校验 tag → 运行 bump 脚本 → `make check` → 构建 linux amd64/arm64，并校验二进制内嵌版本。
2. 进入 `roi-publish` environment，**等待审批**（在 environment 里配置 Required reviewers）。
3. 上传前校验：目标 key 在 TOS 上的当前内容必须与对应公开地址返回的内容一致（不存在且公开地址 404 视为新对象）。
4. 用 tosutil 上传；回读公开地址，校验内容与上传文件一致、内嵌版本等于 tag（amd64 还会执行 `roi version`）。
5. 校验通过后，把 `feat: release <tag>` 提交推送到 `main`（基于构建时的提交；若 main 已前进则失败，需重跑）。

### 需要配置（environment `roi-publish`）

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
| `ROI_PUSH_TOKEN` | 能向 `main` 推送的令牌：fine-grained PAT 或 GitHub App token，仓库权限 `Contents: Read and write`；若 main 有分支保护，该身份需在绕过名单中 |

### 注意

- 公开地址若经 CDN，刚上传过的对象可能因缓存导致上传前校验不一致，等缓存刷新后重跑即可。
- 手工路径 `make build-all-push` 仍可用，但推荐走工作流以获得审批与校验。
