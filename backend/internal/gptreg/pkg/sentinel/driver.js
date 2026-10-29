// driver.js —— 在 env.js + 真实 sdk.js 之上跑 requirements/solve 两个动作。
//
// 语义与上游 openai_sentinel_quickjs.js 一致（自研实现）：
//   requirements: 先试公开 API SentinelSDK.init(flow) 并等待 iframe 消息里回传的
//                 proof；超时/无果则回退 __debugP.getRequirementsToken()。
//   solve:        先试公开 API SentinelSDK.token(flow) 拿主 token，随后播一段模拟
//                 用户行为（pointermove/click/scroll/wheel/keydown）再取 SO token；
//                 主 token 拿不到时回退 __debugP 系（getEnforcementToken +
//                 bindProof + turnstile 分支），输出与上游同构的字段。
//
// 完成后调用宿主提供的 __goFinish(JSON)，异常也走 __goFinish 带 error 字段。

(function () {
  'use strict';

  var input = {};
  try { input = JSON.parse(typeof __input === 'string' ? __input : '{}') || {}; } catch (e) {}
  var action = String(input.action || '');
  var flow = String(input.flow || 'authorize_continue');
  var g = globalThis;

  function finish(obj) {
    // 常驻沙箱复用时打 run_id 标签：超时 run 的晚到结果不会污染下一个 Run
    if (input.run_id != null) { try { obj.run_id = input.run_id; } catch (e) {} }
    try { __goFinish(JSON.stringify(obj)); } catch (e) { /* ignore */ }
  }

  function rng(min, max) {
    return min + Math.floor(Math.random() * Math.max(1, max - min + 1));
  }

  function sleep(ms) { return new Promise(function (r) { setTimeout(r, ms); }); }

  function raceTimeout(promise, ms, label) {
    return Promise.race([
      promise,
      new Promise(function (_, rej) { setTimeout(function () { rej(new Error(label + ' timeout')); }, ms); }),
    ]);
  }

  // 模拟用户在页面上的一段行为（sdk 的 SO 采集依赖行为事件）
  async function dispatchBehavior(durationMs) {
    var started = Date.now();
    var moves = rng(12, 16);
    var x = rng(260, 420);
    var y = rng(180, 300);
    for (var i = 0; i < moves; i++) {
      var dx = rng(5, 18);
      var dy = rng(-4, 12);
      x += dx; y += dy;
      await sleep(rng(70, 145));
      g.dispatchEvent('pointermove', { clientX: x, clientY: y, screenX: x, screenY: y, movementX: dx, movementY: dy, buttons: 0 });
    }
    await sleep(rng(90, 220));
    g.dispatchEvent('click', { clientX: x, clientY: y, screenX: x, screenY: y, button: 0, buttons: 0 });
    for (var i2 = 0; i2 < rng(3, 4); i2++) {
      await sleep(rng(80, 180));
      g.scrollY = (g.scrollY || 0) + rng(35, 120);
      g.pageYOffset = g.scrollY;
      g.dispatchEvent('scroll', { scrollX: 0, scrollY: g.scrollY });
    }
    await sleep(rng(80, 160));
    g.dispatchEvent('wheel', { deltaX: 0, deltaY: rng(70, 140), clientX: x, clientY: y });
    var keys = ['L', 'u', 'Tab'];
    for (var i3 = 0; i3 < keys.length; i3++) {
      await sleep(rng(90, 210));
      g.dispatchEvent('keydown', {
        key: keys[i3],
        code: keys[i3] === 'Tab' ? 'Tab' : 'Key' + keys[i3].toUpperCase(),
        repeat: false, altKey: false, ctrlKey: false, metaKey: false,
      });
    }
    var remaining = Math.max(0, Number(durationMs || 0) - (Date.now() - started));
    if (remaining > 0) await sleep(remaining);
  }

  function sdkKeys() {
    var out = [];
    if (g.SentinelSDK) { try { out = Object.keys(g.SentinelSDK); } catch (e) {} }
    return out;
  }

  (async function () {
    if (action === 'requirements') {
      var proof = '';
      try {
        var r = g.SentinelSDK && typeof g.SentinelSDK.init === 'function'
          ? g.SentinelSDK.init(flow) : null;
        if (r && typeof r.then === 'function') {
          await raceTimeout(r, 8000, 'init');
        } else if (r) {
          await sleep(50);
        }
      } catch (e) { /* 落到 debug fallback */ }
      proof = String(g.__capturedProof || '').trim();
      if (proof) { finish({ request_p: proof }); return; }

      var reqP = '';
      try {
        if (g.__debugP && typeof g.__debugP.getRequirementsToken === 'function') {
          var v = g.__debugP.getRequirementsToken();
          if (v && typeof v.then === 'function') v = await raceTimeout(v, 8000, 'getRequirementsToken');
          reqP = String(v || '');
        }
      } catch (e) { /* fallthrough */ }
      finish({ request_p: reqP });
      return;
    }

    if (action === 'solve') {
      var mainToken = '';
      try {
        var r2 = g.SentinelSDK && typeof g.SentinelSDK.token === 'function'
          ? g.SentinelSDK.token(flow) : null;
        if (r2 && typeof r2.then === 'function') {
          mainToken = await raceTimeout(r2, 8000, 'token');
        } else if (r2) {
          mainToken = r2;
        }
      } catch (e) { mainToken = ''; }

      if (mainToken) {
        await dispatchBehavior(Number(input.behavior_duration_ms || 4200));
        var soToken = '';
        try {
          var so = g.SentinelSDK && typeof g.SentinelSDK.sessionObserverToken === 'function'
            ? g.SentinelSDK.sessionObserverToken(flow) : null;
          if (so && typeof so.then === 'function') so = await raceTimeout(so, 5000, 'SO');
          soToken = String(so || '');
        } catch (e) { soToken = ''; }
        finish({ token: String(mainToken), so_token: soToken });
        return;
      }

      // debug fallback（与上游同构）：拿 enforcement token + 显式绑定 challenge/proof
      try {
        var challenge = input.challenge || {};
        var requestP = String(input.request_p || '').trim();
        if (!requestP) throw new Error('missing request_p');
        var finalP = await g.__debugP.getEnforcementToken(challenge);
        if (typeof g.SentinelSDK.__debug_bindProof === 'function') {
          g.SentinelSDK.__debug_bindProof(challenge, requestP);
        }
        var dx = challenge && challenge.turnstile ? challenge.turnstile.dx : null;
        var tValue = null;
        if (dx && typeof g.SentinelSDK.__debug_n === 'function') {
          tValue = await g.SentinelSDK.__debug_n(challenge, dx);
        }
        finish({ final_p: String(finalP || ''), t: tValue != null ? String(tValue) : null, so_token: '' });
        return;
      } catch (e) {
        finish({ error: 'solve fallback failed: ' + ((e && e.message) || e) });
        return;
      }
    }

    finish({ error: 'unsupported action: ' + action });
  })().catch(function (e) {
    finish({ error: String((e && e.stack) || e) });
  });
})();
