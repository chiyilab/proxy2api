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
	"strings"
	"time"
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
func classifyImage(client *http.Client, ycKey, imageB64, question string, log func(string)) (int, error) {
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
		ErrorID          int    `json:"errorId"`
		ErrorDescription string `json:"errorDescription"`
		TaskID           int64  `json:"taskId"`
	}
	if json.Unmarshal(raw, &cj) != nil {
		return 0, fmt.Errorf("classify createTask parse: %.200s", raw)
	}
	if cj.ErrorID != 0 {
		return 0, fmt.Errorf("classify createTask: %s", cj.ErrorDescription)
	}
	log(fmt.Sprintf("classify task %d", cj.TaskID))
	delay := 800 * time.Millisecond
	for until := time.Now().Add(120 * time.Second); time.Now().Before(until); {
		time.Sleep(delay)
		if delay < 3*time.Second {
			delay += 800 * time.Millisecond
		}
		poll, _ := json.Marshal(map[string]any{"clientKey": ycKey, "taskId": cj.TaskID})
		pr, err := client.Post("https://api.yescaptcha.com/getTaskResult", "application/json", bytes.NewReader(poll))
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
			for _, k := range []string{"objects", "index", "answer"} {
				if arr, ok := rj.Solution[k].([]any); ok && len(arr) > 0 {
					if f, ok := arr[0].(float64); ok {
						log(fmt.Sprintf("classify → %v", arr[0]))
						return int(f), nil
					}
				}
				if f, ok := rj.Solution[k].(float64); ok {
					return int(f), nil
				}
			}
			return 0, fmt.Errorf("classify solution shape: %.200s", praw)
		}
		if rj.ErrorID != 0 {
			return 0, fmt.Errorf("classify getTaskResult: %s", rj.ErrorDescription)
		}
	}
	return 0, fmt.Errorf("classify timeout")
}

// SolveArkGame drives /fc/gfct/ + /fc/ca/ until the session is answered.
// Returns true when the arkose session is solved server-side.
func (m *sherlockMint) SolveArkGame(session, ycKey string) (bool, error) {
	form := url.Values{
		"token": {session}, "sid": {"us-west-2"}, "render_type": {"canvas"},
		"lang": {""}, "isAudioGame": {"false"}, "is_compatibility_mode": {"false"},
		"apiBreakerVersion": {"green"}, "analytics_tier": {"40"},
	}
	gf, err := m.client.PostForm(arkHost+"/fc/gfct/", form)
	if err != nil {
		return false, err
	}
	gfRaw, _ := io.ReadAll(gf.Body)
	gf.Body.Close()
	var gfj struct {
		ChallengeID string `json:"challengeID"`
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
	m.vlog(fmt.Sprintf("gfct ok instr=%q waves=%d", gfj.GameData.InstructionString, gfj.GameData.Waves))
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
		img, err := m.client.Do(ireq)
		if err != nil {
			return false, err
		}
		imgRaw, _ := io.ReadAll(img.Body)
		img.Body.Close()
		if img.StatusCode != 200 {
			return false, fmt.Errorf("wave%d image %d", w, img.StatusCode)
		}
		idx, err := classifyImage(m.client, ycKey, base64.StdEncoding.EncodeToString(imgRaw), gfj.GameData.InstructionString, func(s string) { m.vlog(s) })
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
			"session_token": {session}, "game_token": {gfj.ChallengeID}, "sid": {"us-west-2"},
			"render_type": {"canvas"}, "analytics_tier": {"40"}, "is_compatibility_mode": {"false"},
			"ecdata": {ecdata}, "guess": {encGuess(string(gj), session)},
			"tguess": {encGuess(string(tj), session)}, "bio": {genBio()},
		}
		ca, err := m.client.PostForm(arkHost+"/fc/ca/", caForm)
		if err != nil {
			return false, err
		}
		caRaw, _ := io.ReadAll(ca.Body)
		ca.Body.Close()
		m.vlog(fmt.Sprintf("wave%d ca %d %.300s", w, ca.StatusCode, caRaw))
		if ca.StatusCode != 200 {
			return false, fmt.Errorf("ca %d: %.200s", ca.StatusCode, caRaw)
		}
		var caj struct {
			Solved   bool     `json:"solved"`
			Response string   `json:"response"`
			Imgs     []string `json:"_challenge_imgs"`
		}
		if json.Unmarshal(caRaw, &caj) != nil {
			return false, fmt.Errorf("ca parse: %.200s", caRaw)
		}
		if caj.Solved || caj.Response == "answered" {
			m.vlog("game SOLVED")
			return true, nil
		}
		if len(caj.Imgs) == 0 {
			return false, fmt.Errorf("no next image: %.200s", caRaw)
		}
		imgURL = caj.Imgs[0]
	}
	return false, nil
}
