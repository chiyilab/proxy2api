// 两条推送路径：
// 1) 实时：监听真实浏览器发往 firefly-3p 的请求，抓 x-arp-session-id / x-nonce /
//    authorization 一起推给后端。这是唯一被实测证明能 200 的组合（ARP 与 nonce
//    绑定在同一会话，且为真实浏览器现场签发）。
// 2) 兜底：每 60s 推 cookie 里的 sherlockToken（没有 nonce 时后端会自行计算）。
const APIS = [
  'http://127.0.0.1:8080/internal/adobe/arp',
  'http://127.0.0.1:6061/internal/adobe/arp',
];
const DOMAIN = 'https://firefly.adobe.com';
const INTERVAL = 60_000;

async function push(payload) {
  for (const api of APIS) {
    try {
      const resp = await fetch(api, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(payload),
      });
      if (resp.ok) {
        await chrome.storage.local.set({ lastPush: Date.now(), api, kind: payload.nonce ? 'request' : 'cookie' });
        return true;
      }
    } catch (e) {
      // 该端口没起服务，试下一个。
    }
  }
  return false;
}

// 1) 实时抓真实请求（含 header，需 extraHeaders 才能看到 x-nonce/x-arp）
chrome.webRequest.onBeforeSendHeaders.addListener(
  (details) => {
    if (details.method !== 'POST') return;
    const h = {};
    for (const { name, value } of details.requestHeaders || []) h[name.toLowerCase()] = value;
    const arp = h['x-arp-session-id'];
    if (!arp) return;
    const token = (h['authorization'] || '').replace(/^Bearer\s+/i, '');
    push({ arp, nonce: h['x-nonce'] || '', token }).then((ok) => {
      if (ok) console.log('[arp-feeder] live request pushed arp=' + arp.length + ' nonce=' + (h['x-nonce'] || '').length);
    });
  },
  { urls: ['https://firefly-3p.ff.adobe.io/*'] },
  ['requestHeaders', 'extraHeaders']
);

// 2) 兜底：cookie 里的 sherlockToken
async function pushCookie() {
  let cookie;
  try {
    cookie = await chrome.cookies.get({ url: DOMAIN, name: 'sherlockToken' });
  } catch (e) {
    return;
  }
  if (!cookie || !cookie.value) return;
  await push({ arp: cookie.value });
}

chrome.runtime.onInstalled.addListener(() => {
  pushCookie();
  setInterval(pushCookie, INTERVAL);
});
chrome.runtime.onStartup.addListener(() => {
  pushCookie();
  setInterval(pushCookie, INTERVAL);
});
setInterval(pushCookie, INTERVAL);
pushCookie();
