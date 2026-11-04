# 离线包自动打包

发布新版本后，打包机自动打 amd64、arm64、all 三个离线包，通过火山云内网上传到 TOS。

- 机器：火山云北京区 `115.190.73.228`，用 systemd timer 运行，每 30 分钟查一次 GitHub 最新 release。
- 只处理最新版本里还不存在的包，不会覆盖已有的包，也不会补旧版本。
- 日志：`journalctl -u rainbond-offline-watch`。
- 群通知：包上传完成、连续失败超过 1 小时（只发一次）、失败后恢复。

## 安装

1. 安装 `containerd`、`zstd`、`jq` 和 `/usr/local/bin/tosutil`。
2. 用只能写 `rainbond-pkg/roi/` 的密钥配置 tosutil，内网地址：
   `tosutil config -i <AK> -k <SK> -e tos-cn-beijing.ivolces.com -re cn-beijing`
   命令前加一个空格，避免写入 shell 历史。
3. 写 `/etc/rainbond-offline/env`（权限 600），内容是能读 `goodrain/roi` 的只读令牌：`GH_TOKEN=<token>`。
4. 把 `rbd-notify` 放到 `/usr/local/bin`，在 `/etc/rbd-notify.env`（权限 600）写 `FEISHU_WEBHOOK` 和 `FEISHU_SECRET`。
5. 安装脚本和 timer：

   ```bash
   install -m 755 package-scripts/offline-release-watch.sh /usr/local/bin/rainbond-offline-watch
   install -m 644 package-scripts/systemd/rainbond-offline-watch.* /etc/systemd/system/
   systemctl daemon-reload
   systemctl enable --now rainbond-offline-watch.timer
   ```

已安装的脚本会在下一次打包成功后自动更新。
