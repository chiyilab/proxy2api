// 每 60s 读一次已登录 firefly.adobe.com 的 sherlockToken，推给本机 vivid2api。
// Adobe 3p 生图只认真实浏览器现场签发、且还在寿命内的 ARP；VM 造的一律 408。
const APIS = [
  'http://127.0.0.1:8080/internal/adobe/arp',
  'http://127.0.0.1:6061/internal/adobe/arp',
];
const DOMAIN = 'https://firefly.adobe.com';
const INTERVAL = 60_000;

async function push() {
  let cookie;
  try {
    cookie = await chrome.cookies.get({ url: DOMAIN, name: 'sherlockToken' });
  } catch (e) {
    return;
  }
  if (!cookie || !cookie.value) return;

  for (const api of APIS) {
    try {
      const resp = await fetch(api, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ arp: cookie.value }),
      });
      if (resp.ok) {
        await chrome.storage.local.set({ lastPush: Date.now(), len: cookie.value.length, api });
        console.log('[arp-feeder] pushed len=' + cookie.value.length + ' -> ' + api);
        return;
      }
    } catch (e) {
      // 该端口没起服务，试下一个。
    }
  }
}

chrome.runtime.onInstalled.addListener(() => {
  push();
  setInterval(push, INTERVAL);
});
chrome.runtime.onStartup.addListener(() => {
  push();
  setInterval(push, INTERVAL);
});
setInterval(push, INTERVAL);
push();
