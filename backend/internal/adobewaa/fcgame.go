package adobewaa

// Arkose FunCaptcha 图像游戏纯协议求解 —— lib/fcgame.mjs 的 Go 移植:
//   1) POST /fc/gfct/           → challengeID + game_data + _challenge_imgs[0]
//   2) 分类                    → YesCaptcha FunCaptchaClassification(按张计费)
//   3) POST /fc/ca/             → guess AES-256-CBC(EVP_BytesToKey, session 派生 key)
//   4) 循环 waves → solved/answered → 服务端把 session 标记为已答,
//      gt2 拿到的同一 token 随即有效(onCompleted 未必回调)

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/md5"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/cyi-cc/vivid2api/backend/internal/waa/goja"
)

const arkHost = "https://arks-client.adobe.com"

func evpKDF(pass, salt []byte) []byte {
	var out, blk []byte
	for len(out) < 32 {
		h := md5.New()
		h.Write(blk)
		h.Write(pass)
		h.Write(salt)
		blk = h.Sum(nil)
		out = append(out, blk...)
	}
	return out[:32]
}

func randBytes(n int) []byte {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return b
}

// encGuess mirrors CryptoJS AES.encrypt(plain, pass) {ct,iv,s}
func encGuess(plain, pass string) string {
	salt := randBytes(8)
	key := evpKDF([]byte(pass), salt)
	iv := randBytes(16)
	block, _ := aes.NewCipher(key)
	padded := pkcs7([]byte(plain), aes.BlockSize)
	ct := make([]byte, len(padded))
	cipher.NewCBCEncrypter(block, iv).CryptBlocks(ct, padded)
	j, _ := json.Marshal(map[string]string{
		"ct": base64.StdEncoding.EncodeToString(ct),
		"iv": hex.EncodeToString(iv),
		"s":  hex.EncodeToString(salt),
	})
	return string(j)
}

func pkcs7(b []byte, bs int) []byte {
	pad := bs - len(b)%bs
	return append(b, bytes.Repeat([]byte{byte(pad)}, pad)...)
}

func randInt(lo, hi int) int64 { // [lo,hi)
	n, _ := rand.Int(rand.Reader, big.NewInt(int64(hi-lo)))
	return int64(lo) + n.Int64()
}

// classifyImage posts one FunCaptchaClassification task and polls for the answer.
// pickSolutionIdx:solution 里找图片索引 — objects:[i] / index:i / answer:i
func pickSolutionIdx(sol map[string]any, log func(string)) (int, bool) {
	for _, k := range []string{"objects", "index", "answer"} {
		if arr, ok := sol[k].([]any); ok && len(arr) > 0 {
			if f, ok := arr[0].(float64); ok {
				log(fmt.Sprintf("classify → %v", arr[0]))
				return int(f), true
			}
		}
		if f, ok := sol[k].(float64); ok {
			log(fmt.Sprintf("classify → %v", f))
			return int(f), true
		}
	}
	return 0, false
}

func classifyImage(client httpDoer, ycKey, imageB64, question string, log func(string)) (int, error) {
	if os.Getenv("ARK_LOCAL_SOLVE") != "" {
		return classifyLocal(imageB64, question, log)
	}
	create, _ := json.Marshal(map[string]any{
		"clientKey": ycKey,
		"task":      map[string]any{"type": "FunCaptchaClassification", "image": imageB64, "question": question},
	})
	req, _ := http.NewRequest(http.MethodPost, "https://api.yescaptcha.com/createTask", bytes.NewReader(create))
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	var cj struct {
		ErrorID          int            `json:"errorId"`
		ErrorDescription string         `json:"errorDescription"`
		TaskID           any            `json:"taskId"`
		Status           string         `json:"status"`
		Solution         map[string]any `json:"solution"`
	}
	if json.Unmarshal(raw, &cj) != nil {
		return 0, fmt.Errorf("classify createTask parse: %.200s", raw)
	}
	if cj.ErrorID != 0 {
		return 0, fmt.Errorf("classify createTask: %s", cj.ErrorDescription)
	}
	// createTask 已 ready(YC v3 同步返回 solution)
	if cj.Status == "ready" && cj.Solution != nil {
		if idx, ok := pickSolutionIdx(cj.Solution, log); ok {
			return idx, nil
		}
	}
	log(fmt.Sprintf("classify task %v", cj.TaskID))
	delay := 800 * time.Millisecond
	for until := time.Now().Add(120 * time.Second); time.Now().Before(until); {
		time.Sleep(delay)
		if delay < 3*time.Second {
			delay += 800 * time.Millisecond
		}
		poll, _ := json.Marshal(map[string]any{"clientKey": ycKey, "taskId": cj.TaskID})
		preq, _ := http.NewRequest(http.MethodPost, "https://api.yescaptcha.com/getTaskResult", bytes.NewReader(poll))
		preq.Header.Set("Content-Type", "application/json")
		pr, err := client.Do(preq)
		if err != nil {
			return 0, err
		}
		praw, _ := io.ReadAll(pr.Body)
		pr.Body.Close()
		var rj struct {
			Status           string         `json:"status"`
			ErrorID          int            `json:"errorId"`
			ErrorDescription string         `json:"errorDescription"`
			Solution         map[string]any `json:"solution"`
		}
		if json.Unmarshal(praw, &rj) != nil {
			continue
		}
		if rj.Status == "ready" {
			if idx, ok := pickSolutionIdx(rj.Solution, log); ok {
				return idx, nil
			}
			return 0, fmt.Errorf("classify solution shape: %.200s", praw)
		}
		if rj.ErrorID != 0 {
			return 0, fmt.Errorf("classify getTaskResult: %s", rj.ErrorDescription)
		}
	}
	return 0, fmt.Errorf("classify timeout")
}

// classifyYes wraps classifyImage for raw image bytes.
func classifyYes(ycKey string, imgRaw []byte, instr string, log func(args ...any)) (int, error) {
	return classifyImage(&http.Client{Timeout: 60 * time.Second}, ycKey, base64.StdEncoding.EncodeToString(imgRaw), instr, func(s string) { log(s) })
}

// classifyLocal 本地待答模式:题图+题面落到 ARK_SOLVE_DIR(默认 F:\_arksolve),
// 轮询 a_NNN.txt 里的索引(0-8)。给"我来读图"这种无验证码服务的玩法用。
func classifyLocal(imageB64, question string, log func(string)) (int, error) {
	dir := os.Getenv("ARK_SOLVE_DIR")
	if dir == "" {
		dir = `F:\_arksolve`
	}
	_ = os.MkdirAll(dir, 0o755)
	n := 0
	for i := 0; ; i++ {
		if _, err := os.Stat(filepath.Join(dir, fmt.Sprintf("q_%03d.png", i))); os.IsNotExist(err) {
			n = i
			break
		}
	}
	img, err := base64.StdEncoding.DecodeString(imageB64)
	if err != nil {
		return 0, fmt.Errorf("local solve decode: %w", err)
	}
	if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("q_%03d.png", n)), img, 0o644); err != nil {
		return 0, err
	}
	_ = os.WriteFile(filepath.Join(dir, fmt.Sprintf("q_%03d.txt", n)), []byte(question), 0o644)
	log(fmt.Sprintf("LOCAL-SOLVE dump q_%03d — 等 a_%03d.txt(索引 0-8)", n, n))
	ans := filepath.Join(dir, fmt.Sprintf("a_%03d.txt", n))
	deadline := time.Now().Add(15 * time.Minute)
	for time.Now().Before(deadline) {
		if b, err := os.ReadFile(ans); err == nil {
			if v, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil {
				return v, nil
			}
		}
		select {
		case <-time.After(time.Second):
		}
	}
	return 0, fmt.Errorf("local solve timeout q_%03d", n)
}

// SolveArkGame drives /fc/gfct/ + /fc/ca/ until the session is answered.
// session 参数可传完整 token —— 裸 id 用于 session_token 字段,
// |r=<region> 用于 sid(跨区 session 用错 sid 会判答题无效)
func (m *sherlockMint) SolveArkGame(session, ycKey string) (bool, error) {
	// 真 Edge:sid = token 里 r=<region> —— 裸 id 没有 |r=,先抽 region
	sid := "us-west-2"
	if mm := regexp.MustCompile(`\|r=([a-z-0-9]+)\|`).FindStringSubmatch(session); mm != nil {
		sid = mm[1]
	}
	session = strings.SplitN(session, "|", 2)[0]
	// 真浏览器游戏启动链:bootstrap 先 GET /fc/init-load/?session_token=
	// (会话标记 challenge 开始),再 createNewGame→gfct —— 跳过 init-load
	// 的话 ca 答题不绑定 session 完结,Susi 那边永远是 captcha_required
	// 真浏览器:游戏 iframe 先 GET index.html?session=…(注册 session 的
	// game 态),再 init-load → gfct。不先拉页面,game 型 session 直接 DENIED
	for _, u := range []string{
		arkHost + "/cdn/fc/assets/ec-game-core/1.40.0/standard/index.html?session=" + url.QueryEscape(session),
		arkHost + "/fc/init-load/?session_token=" + url.QueryEscape(session),
	} {
		g, _ := http.NewRequest(http.MethodGet, u, nil)
		if m.opts.UserAgent != "" {
			g.Header.Set("User-Agent", m.opts.UserAgent)
		}
		g.Header.Set("Referer", "https://arks-client.adobe.com/")
		if resp, err := m.client.Do(g); err == nil {
			io.ReadAll(resp.Body)
			resp.Body.Close()
			m.vlog(fmt.Sprintf("pre-gfct GET %d %s", resp.StatusCode, u[:min(len(u), 80)]))
		}
	}
	// 真 Edge 实测 gfct/ca headers:ARID+timestamp cookie、x-requested-with、
	// x-newrelic-timestamp(=timestamp cookie 值)、cache-control:no-cache、
	// referer=enforcement frame —— 缺 ARID cookie 答题不绑定 session,服务端不认
	enfRef := "https://arks-client.adobe.com/v2/4.6.1/enforcement.6d450e22d179b1343143a539d5b90815.html"
	if m.enfURL != "" {
		enfRef = m.enfURL // 会话自己的 enforcement 版本 —— 错版 Referer 直接 DENIED
	}
	newrelic := strconv.FormatInt(time.Now().UnixMilli(), 10)
	post := func(u string, form url.Values) (*http.Response, error) {
		r, _ := http.NewRequest(http.MethodPost, u, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded; charset=UTF-8")
		if m.opts.UserAgent != "" {
			r.Header.Set("User-Agent", m.opts.UserAgent)
		}
		r.Header.Set("Accept", "*/*")
		r.Header.Set("Referer", enfRef)
		r.Header.Set("Origin", "https://arks-client.adobe.com")
		r.Header.Set("Cache-Control", "no-cache")
		r.Header.Set("X-Requested-With", "XMLHttpRequest")
		r.Header.Set("X-NewRelic-Timestamp", newrelic)
		ck := m.cookieGet()
		if !strings.Contains(ck, "timestamp=") {
			if ck != "" {
				ck += "; "
			}
			ck += "timestamp=" + newrelic + "999"
		}
		if ck != "" {
			r.Header.Set("Cookie", ck)
		}
		return m.client.Do(r)
	}
	form := url.Values{
		"token": {session}, "sid": {sid}, "render_type": {"canvas"},
		"lang": {"en"}, "isAudioGame": {"false"}, "is_compatibility_mode": {"false"},
		"apiBreakerVersion": {"green"}, "analytics_tier": {"40"},
	}
	gf, err := post(arkHost+"/fc/gfct/", form)
	if err != nil {
		return false, err
	}
	gfRaw, _ := io.ReadAll(gf.Body)
	gf.Body.Close()
	var gfj struct {
		ChallengeID string            `json:"challengeID"`
		StringTable map[string]string `json:"string_table"`
		GameData    struct {
			InstructionString string `json:"instruction_string"`
			Waves             int    `json:"waves"`
			CustomGUI         struct {
				Imgs []string `json:"_challenge_imgs"`
			} `json:"customGUI"`
		} `json:"game_data"`
	}
	if err := json.Unmarshal(gfRaw, &gfj); err != nil || gfj.ChallengeID == "" {
		return false, fmt.Errorf("gfct %d: %.200s", gf.StatusCode, gfRaw)
	}
	instr := gfj.GameData.InstructionString
	// instruction_string 是模板键 —— 真实题干在 string_table 的 "4.instructions-<key>"
	if q, ok := gfj.StringTable["4.instructions-"+instr]; ok && q != "" {
		instr = q
	}
	// 题干带 <b> 等 HTML —— YC 的 FunCaptchaClassification 按纯文本题型
	// 匹配,带标签直接报 错误的问题ID。剥掉再发
	instr = regexp.MustCompile(`<[^>]+>`).ReplaceAllString(instr, "")
	instr = strings.TrimSpace(regexp.MustCompile(`\s+`).ReplaceAllString(instr, " "))
	m.vlog(fmt.Sprintf("gfct ok instr=%q waves=%d", instr, gfj.GameData.Waves))
	waves := gfj.GameData.Waves
	if waves <= 0 || waves > 12 {
		waves = 6
	}
	imgURL := gfj.GameData.CustomGUI.Imgs[0]

	ecdata := base64.StdEncoding.EncodeToString([]byte(`{"height":450,"width":400}`))
	var mbio []string
	bt, bx, by := 800+randInt(0, 700), 150+randInt(0, 150), 200+randInt(0, 120)
	bioSeg := func(nx, ny int64) {
		steps := 8 + randInt(0, 10)
		dx, dy := float64(nx-bx)/float64(steps), float64(ny-by)/float64(steps)
		for i := int64(0); i < steps; i++ {
			bt += 12 + randInt(0, 28)
			bx += int64(dx) + randInt(-2, 3)
			by += int64(dy) + randInt(-2, 3)
			mbio = append(mbio, fmt.Sprintf("%d,0,%d,%d", bt, bx, by))
		}
		bt += 60 + randInt(0, 150)
		mbio = append(mbio, fmt.Sprintf("%d,1,%d,%d", bt, nx, ny))
		bt += 30 + randInt(0, 80)
		mbio = append(mbio, fmt.Sprintf("%d,2,%d,%d", bt, nx, ny))
	}
	genBio := func() string {
		j, _ := json.Marshal(map[string]string{"mbio": strings.Join(mbio, ";"), "tbio": "", "kbio": "", "fbio": "0"})
		return base64.StdEncoding.EncodeToString(j)
	}

	var idxs []int
	for w := 0; w < waves; w++ {
		ireq, _ := http.NewRequest(http.MethodGet, imgURL, nil)
		if m.opts.UserAgent != "" {
			ireq.Header.Set("User-Agent", m.opts.UserAgent)
		}
		ireq.Header.Set("Referer", "https://arks-client.adobe.com/")
		img, err := m.client.Do(ireq)
		if err != nil {
			return false, err
		}
		imgRaw, _ := io.ReadAll(img.Body)
		img.Body.Close()
		if img.StatusCode != 200 {
			return false, fmt.Errorf("wave%d image %d", w, img.StatusCode)
		}
		idx, err := classifyImage(m.client, ycKey, base64.StdEncoding.EncodeToString(imgRaw), instr, func(s string) { m.vlog(s) })
		if err != nil {
			return false, fmt.Errorf("wave%d: %w", w, err)
		}
		idxs = append(idxs, idx)
		bioSeg(150+int64(idx)*60+randInt(0, 30), 220+randInt(0, 80))
		m.vlog(fmt.Sprintf("wave%d idx=%d", w, idx))

		guesses := make([]map[string]int, len(idxs))
		for i, ix := range idxs {
			guesses[i] = map[string]int{"index": ix}
		}
		gj, _ := json.Marshal(guesses)
		tj, _ := json.Marshal([]map[string]string{{"index1": fmt.Sprint(idx)}})
		caForm := url.Values{
			"session_token": {session}, "game_token": {gfj.ChallengeID}, "sid": {sid},
			"render_type": {"canvas"}, "analytics_tier": {"40"}, "is_compatibility_mode": {"false"},
			"ecdata": {ecdata}, "guess": {encGuess(string(gj), session)},
			"tguess": {encGuess(string(tj), session)}, "bio": {genBio()},
		}
		ca, err := post(arkHost+"/fc/ca/", caForm)
		if err != nil {
			return false, err
		}
		caRaw, _ := io.ReadAll(ca.Body)
		ca.Body.Close()
		m.vlog(fmt.Sprintf("wave%d ca %d %.900s", w, ca.StatusCode, caRaw))
		if ca.StatusCode != 200 {
			return false, fmt.Errorf("ca %d: %.200s", ca.StatusCode, caRaw)
		}
		var caj struct {
			Solved        bool     `json:"solved"`
			Response      string   `json:"response"`
			Imgs          []string `json:"_challenge_imgs"`
			SessionToken  string   `json:"session_token"`
			DecryptionKey string   `json:"decryption_key"`
		}
		if json.Unmarshal(caRaw, &caj) != nil {
			return false, fmt.Errorf("ca parse: %.200s", caRaw)
		}
		if caj.Solved || caj.Response == "answered" {
			m.vlog("game SOLVED")
			if caj.SessionToken != "" && caj.SessionToken != session {
				m.vlog("ca session_token updated: " + caj.SessionToken[:min(len(caj.SessionToken), 80)])
			}
			return true, nil
		}
		if len(caj.Imgs) == 0 {
			return false, fmt.Errorf("no next image: %.200s", caRaw)
		}
		imgURL = caj.Imgs[0]
	}
	return false, nil
}

// SolveViaApiCheck 把猜题交给 api.js 自己的 window.checkAnswer ——
// api.js 亲手打 /fc/ca、亲手完结会话、亲手 onCompleted,
// 服务端留下的 session 状态和真实浏览器完全一致。
func (m *sherlockMint) SolveViaApiCheck(session, ycKey string) (bool, error) {
	sidRegion := "us-west-2"
	if mm := regexp.MustCompile(`\|r=([a-z-0-9]+)`).FindStringSubmatch(session); mm != nil {
		sidRegion = mm[1]
	}
	session = strings.SplitN(session, "|", 2)[0]
	runJS := func(js string) (goja.Value, error) {
		ch := make(chan goja.Value, 1)
		ech := make(chan error, 1)
		m.loop.post(func() {
			v, e := m.vm.RunString(js)
			if e != nil {
				ech <- e
				return
			}
			ch <- v
		})
		select {
		case v := <-ch:
			return v, nil
		case e := <-ech:
			return nil, e
		case <-time.After(8 * time.Second):
			return nil, fmt.Errorf("js eval timeout")
		}
	}
	// 1) 等 api.js 自己打 gfct(doHTTP 已存)+ 挂上 checkAnswer
	var gfj struct {
		ChallengeID  string            `json:"challengeID"`
		SessionToken string            `json:"session_token"`
		StringTable  map[string]string `json:"string_table"`
		GameData     struct {
			InstructionString string `json:"instruction_string"`
			Waves             int    `json:"waves"`
			CustomGUI         struct {
				Imgs []string `json:"_challenge_imgs"`
			} `json:"customGUI"`
		} `json:"game_data"`
	}
	deadline := time.Now().Add(40 * time.Second)
	if os.Getenv("ARK_LOCAL_SOLVE") != "" {
		deadline = time.Now().Add(10 * time.Minute) // api.js 自己的 pows 要磨一阵才到 game
	}
	for {
		if m.apiGfctResp != "" {
			if json.Unmarshal([]byte(m.apiGfctResp), &gfj) == nil && len(gfj.GameData.CustomGUI.Imgs) > 0 {
				break
			}
		}
		if time.Now().After(deadline) {
			return false, fmt.Errorf("api.js gfct never arrived")
		}
		time.Sleep(500 * time.Millisecond)
	}
	m.vlog(fmt.Sprintf("api gfct challengeID=%s", gfj.ChallengeID))
	for {
		v, err := runJS(`typeof window.checkAnswer`)
		if err == nil && v.String() == "function" {
			break
		}
		if time.Now().After(deadline) {
			return false, fmt.Errorf("window.checkAnswer never defined")
		}
		time.Sleep(400 * time.Millisecond)
	}
	instr := gfj.GameData.InstructionString
	if q, ok := gfj.StringTable["4.instructions-"+instr]; ok && q != "" {
		instr = q
	}
	instr = strings.TrimSpace(regexp.MustCompile(`\s+`).ReplaceAllString(
		regexp.MustCompile(`<[^>]+>`).ReplaceAllString(instr, ""), " "))
	waves := gfj.GameData.Waves
	if waves <= 0 || waves > 12 {
		waves = 6
	}
	imgURL := gfj.GameData.CustomGUI.Imgs[0]
	m.vlog(fmt.Sprintf("api-solve instr=%q waves=%d", instr, waves))

	var idxs []int
	for w := 0; w < waves; w++ {
		ireq, _ := http.NewRequest(http.MethodGet, imgURL, nil)
		if m.opts.UserAgent != "" {
			ireq.Header.Set("User-Agent", m.opts.UserAgent)
		}
		ireq.Header.Set("Referer", "https://arks-client.adobe.com/")
		img, err := m.client.Do(ireq)
		if err != nil {
			return false, err
		}
		imgRaw, _ := io.ReadAll(img.Body)
		img.Body.Close()
		if img.StatusCode != 200 {
			return false, fmt.Errorf("img %d", img.StatusCode)
		}
		idx, err := classifyYes(ycKey, imgRaw, instr, m.vlog)
		if err != nil {
			return false, err
		}
		idxs = append(idxs, idx)
		m.vlog(fmt.Sprintf("api-wave%d img bytes=%d idx=%d", w, len(imgRaw), idx))

		// 累计 guesses → API_BREAKERS.green 同款加密 → window.checkAnswer
		guesses := make([]map[string]int, len(idxs))
		for i, x := range idxs {
			guesses[i] = map[string]int{"index": x}
		}
		gj, _ := json.Marshal(guesses)
		guess := encGuess(string(gj), session)

		callJS := fmt.Sprintf(`(function(){
			try {
				globalThis.__caResp = null;
				window.checkAnswer(%q, %q, %q, %q, function(resp){
					try { globalThis.__caResp = String(resp); } catch(e){}
				});
				return "called";
			} catch(e){ return "ERR "+String(e); }
		})()`, sidRegion, session, gfj.ChallengeID, guess)
		if _, err := runJS(callJS); err != nil {
			return false, err
		}
		// 等 __caResp(api.js 的 ca 回包经它自己的链路)
		var resp string
		for i := 0; i < 60; i++ {
			v, _ := runJS(`String(globalThis.__caResp||"")`)
			if v != nil && v.String() != "" {
				resp = v.String()
				break
			}
			time.Sleep(400 * time.Millisecond)
		}
		if resp == "" {
			return false, fmt.Errorf("checkAnswer wave%d no response", w)
		}
		m.vlog(fmt.Sprintf("api-wave%d ca %.300s", w, resp))
		var caj struct {
			Solved   bool     `json:"solved"`
			Response string   `json:"response"`
			Imgs     []string `json:"_challenge_imgs"`
		}
		if json.Unmarshal([]byte(resp), &caj) != nil {
			return false, fmt.Errorf("ca parse: %.200s", resp)
		}
		if caj.Solved || caj.Response == "answered" {
			m.vlog("api.js game SOLVED — session completed by api.js itself")
			return true, nil
		}
		if len(caj.Imgs) == 0 {
			return false, fmt.Errorf("no next image: %.200s", resp)
		}
		imgURL = caj.Imgs[0]
	}
	return false, nil
}
