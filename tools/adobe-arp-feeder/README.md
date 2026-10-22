# Firefly ARP Feeder（vivid2api）

已登录 `firefly.adobe.com` 的 Edge 每 60 秒把 `sherlockToken` 推给 vivid2api。
Adobe 3p 生图只认浏览器现场签发、且还在寿命内的 ARP：VM 合成的一律 408，
HAR 里的旧 ARP 重放一次后也会 403。

## 安装

1. Edge 打开 `edge://extensions/`，开启「开发人员模式」。
2. 「加载解压缩的扩展」→ 选本目录。
3. 同一个 Edge 里打开 <https://firefly.adobe.com/> 并保持登录。
4. 验证后端收到：

   ```powershell
   curl.exe http://127.0.0.1:8080/internal/adobe/arp
   # {"set":true,"age_seconds":12,"len":744}
   ```

之后号池会优先使用这条热 ARP：`cookie 自带 sherlockToken > 扩展推送 > VM 兜底`。
提交 408 时只作废推送值、不判死账号，扩展下一轮会推新的。

## 远程部署

服务端不在本机时，`RemoteIP` 不是回环需要 `ADOBE_ARP_PUSH_SECRET`，扩展请求头加
`X-Arp-Secret: <同一个值>`，并把 `APIS` 换成服务器地址。
