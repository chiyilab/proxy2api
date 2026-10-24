package adobe

import (
	"encoding/base64"
	"encoding/json"
	"regexp"
	"strings"
	"testing"
)

var (
	arkPat = regexp.MustCompile(`^[0-9a-f]{17}\.[1-9][0-9]{9}\|r=ap-southeast-1\|.*\|rid=[0-9]{1,2}\|ag=101\|`)
	ftrPat = regexp.MustCompile(`^[0-9a-f]{32}_[0-9]{13}_[0-9]{4,5}_UDF43-mnf-a4_31ck__tt$`)
)

func TestARPSessionIDShape(t *testing.T) {
	raw, err := base64.StdEncoding.DecodeString(buildARPSessionID("tok-a"))
	if err != nil {
		t.Fatalf("not base64: %v", err)
	}
	var got struct{ Sid, Ark, Ftr, Bfp string }
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("not json: %v", err)
	}
	if len(got.Bfp) != 36 {
		t.Errorf("bfp not a uuid: %q", got.Bfp)
	}
	if !arkPat.MatchString(got.Ark) {
		t.Errorf("ark shape mismatch:\n%s", got.Ark)
	}
	if !ftrPat.MatchString(got.Ftr) {
		t.Errorf("ftr shape mismatch:\n%s", got.Ftr)
	}
	if len(got.Sid) != 36 {
		t.Errorf("sid not a uuid: %q", got.Sid)
	}
}

// 显式传入的 VM ARP 优先于合成值;同 token 的合成身份跨调用稳定。
func TestARPSessionIDPrefersProvided(t *testing.T) {
	c := NewClient("", "")
	if got := c.arpSessionID("tok-c", "eyJhIjoxfQ=="); got != "eyJhIjoxfQ==" {
		t.Errorf("provided arp not preferred: %q", got)
	}
	// 非 base64 结构的传入值:refreshARPTimestamp 原样透传
	if got := c.arpSessionID("tok-c", "vm-arp-value"); got != "vm-arp-value" {
		t.Errorf("provided arp not preferred: %q", got)
	}
	decode := func(s string) map[string]string {
		raw, err := base64.StdEncoding.DecodeString(s)
		if err != nil {
			t.Fatalf("not base64: %v", err)
		}
		var m map[string]string
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatalf("not json: %v", err)
		}
		return m
	}
	a, b := decode(c.arpSessionID("tok-s", "")), decode(c.arpSessionID("tok-s", ""))
	if a["sid"] != b["sid"] || a["bfp"] != b["bfp"] {
		t.Error("sid/bfp changed across calls for the same token")
	}
	if a["ftr"][:39] != b["ftr"][:39] {
		t.Error("ftr device hex changed across calls for the same token")
	}
}

func TestRefreshARPTimestamp(t *testing.T) {
	mk := func(ftr string) string {
		b, _ := json.Marshal(map[string]string{
			"sid": "4e54df9a-79cf-4569-b40d-fa793e38b727",
			"ftr": ftr,
			"ark": "ark_blob",
			"bfp": "bf",
		})
		return base64.StdEncoding.EncodeToString(b)
	}
	old := "40d7ba7c70ff478e9c212073ec8254c4_1791795834777_27064_UDF43-mnf-a4_31ck__tt"
	raw, err := base64.StdEncoding.DecodeString(refreshARPTimestamp(mk(old)))
	if err != nil {
		t.Fatalf("refreshed arp not base64: %v", err)
	}
	var m map[string]string
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("not json: %v", err)
	}
	parts := strings.Split(m["ftr"], "_")
	if len(parts) != 7 {
		t.Fatalf("ftr segment count changed: %q", m["ftr"])
	}
	if parts[0] != "40d7ba7c70ff478e9c212073ec8254c4" || parts[2] != "27064" || parts[4] != "31ck" || parts[6] != "tt" {
		t.Errorf("ftr fields mangled: %q", m["ftr"])
	}
	if parts[1] == "1791795834777" {
		t.Error("ftr timestamp not bumped")
	}
	if m["sid"] != "4e54df9a-79cf-4569-b40d-fa793e38b727" || m["ark"] != "ark_blob" || m["bfp"] != "bf" {
		t.Errorf("non-ftr fields mangled: %v", m)
	}
	if got := refreshARPTimestamp("!!!not-base64"); got != "!!!not-base64" {
		t.Errorf("garbage input changed: %q", got)
	}
	if got := refreshARPTimestamp(mk("too_short")); got != mk("too_short") {
		t.Error("short ftr changed")
	}
}

func TestARPFromCookie(t *testing.T) {
	if got := ARPFromCookie("a=1; sherlockToken=eyJhIjoxfQ==; b=2"); got != "eyJhIjoxfQ==" {
		t.Errorf("sherlockToken not returned verbatim: %q", got)
	}
	if got := ARPFromCookie("a=1"); got != "" {
		t.Errorf("expected empty for cookie without arp pieces, got %q", got)
	}
	raw, err := base64.StdEncoding.DecodeString(ARPFromCookie(
		"ff_session_guid=4e54df9a-79cf-4569-b40d-fa793e38b727; forterToken=ft_x%3D-v2; arkose=ark_blob; bfp=bf"))
	if err != nil {
		t.Fatalf("reassembled arp not base64: %v", err)
	}
	var m map[string]string
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("not json: %v", err)
	}
	if m["sid"] != "4e54df9a-79cf-4569-b40d-fa793e38b727" || m["ftr"] != "ft_x=-v2" || m["ark"] != "ark_blob" || m["bfp"] != "bf" {
		t.Errorf("reassembled arp mismatch: %v", m)
	}
}

// ---- payloads ----

func TestResolveModelSpec(t *testing.T) {
	// gpt-image-2 上游 version 就是 "2";2.5-flare 用完整名
	spec := ResolveModelSpec("gpt-image-2")
	if spec.UpstreamModelID != "gpt-image" || spec.UpstreamModelVersion != "2" {
		t.Errorf("gpt-image-2 → %+v", spec)
	}
	spec = ResolveModelSpec("gpt-image-2.5-flare")
	if spec.UpstreamModelID != "gpt-image" || spec.UpstreamModelVersion != "gpt-image-2.5-flare" {
		t.Errorf("2.5-flare → %+v", spec)
	}
	if spec := ResolveModelSpec(""); spec.UpstreamModelVersion != "gpt-image-2.5-flare" {
		t.Errorf("empty model → %+v", spec)
	}
}

func TestBuildImagePayloadCandidates(t *testing.T) {
	got := BuildImagePayloadCandidates("gpt-image-2.5-flare", "a cat", "16:9", "4K", nil)
	if len(got) != 3 {
		t.Fatalf("candidates=%d", len(got))
	}
	// 第一候选：显式尺寸（modelSpecificPayload 空 + 顶层 size），指定了尺寸就不再带 auto
	first := got[0]
	if first["modelId"] != "gpt-image" || first["modelVersion"] != "gpt-image-2.5-flare" {
		t.Errorf("model fields: %v / %v", first["modelId"], first["modelVersion"])
	}
	msp0, _ := first["modelSpecificPayload"].(map[string]any)
	if len(msp0) != 0 {
		t.Errorf("first candidate modelSpecificPayload should be empty, got %v", msp0)
	}
	sz0, _ := first["size"].(map[string]int)
	if sz0["width"] != 3840 || sz0["height"] != 2160 {
		t.Errorf("first size: %v (want 3840x2160)", sz0)
	}
	// 第二候选：auto 形态（modelSpecificPayload={"size":"auto"}，无顶层 size）
	second := got[1]
	msp, _ := second["modelSpecificPayload"].(map[string]any)
	if msp["size"] != "auto" {
		t.Errorf("second candidate modelSpecificPayload=%v, want size:auto", msp)
	}
	if _, ok := second["size"]; ok {
		t.Errorf("second candidate must not carry top-level size")
	}

	withRefs := BuildImagePayloadCandidates("gpt-image-2", "p", "1:1", "1K", []string{"b1", "b2"})
	refs, _ := withRefs[0]["referenceBlobs"].([]any)
	if len(refs) != 2 {
		t.Fatalf("referenceBlobs=%v", refs)
	}
	r0, _ := refs[0].(map[string]any)
	if r0["id"] != "b1" || r0["usage"] != "subject" {
		t.Errorf("ref shape: %v", r0)
	}
}

func TestGetSizeTiers(t *testing.T) {
	if s := getSize(gptImageSize, "1K", "1:1", "1:1"); s != [2]int{1024, 1024} {
		t.Errorf("1K: %v", s)
	}
	if s := getSize(gptImageSize, "4K", "9:16", "1:1"); s != [2]int{2160, 3840} {
		t.Errorf("4K 9:16: %v", s)
	}
	if s := getSize(gptImageSize, "999K", "1:1", "1:1"); s != [2]int{2048, 2048} {
		t.Errorf("unknown tier → 2K fallback: %v", s)
	}
}

// ---- 408 打击计数:按号隔离,满 maxARPStrikes 判死,成功清零 ----

func TestARPStrikes(t *testing.T) {
	p := NewPool("")
	if p.dropSession(1) {
		t.Fatal("first strike must not be fatal")
	}
	if !p.dropSession(1) {
		t.Fatalf("strike #%d must be fatal", maxARPStrikes)
	}
	// 另一账号不受影响
	if p.dropSession(2) {
		t.Error("account 2 must not inherit account 1's strikes")
	}
	p.clearStrikes(1)
	if p.dropSession(1) {
		t.Error("cleared strikes must restart the count")
	}
}

func TestEvictAccount(t *testing.T) {
	p := NewPool("")
	p.dropSession(7)
	p.EvictAccount(7)
	p.mu.Lock()
	_, strikes := p.strikes[7]
	_, arp := p.arps[7]
	p.mu.Unlock()
	if strikes || arp {
		t.Error("evicted account state not fully cleared")
	}
}

func TestImageMIME(t *testing.T) {
	cases := []struct {
		data []byte
		want string
	}{
		{[]byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A}, "image/png"},
		{[]byte{0xFF, 0xD8, 0xFF, 0xE0}, "image/jpeg"},
		{append([]byte("RIFFxxxxWEBP"), 0), "image/webp"},
		{[]byte("GIF89a"), "image/gif"},
		{[]byte("garbage"), "image/png"},
	}
	for i, c := range cases {
		if got := imageMIME(c.data, nil); got != c.want {
			t.Errorf("case %d: got %s want %s", i, got, c.want)
		}
	}
}

func TestMaxReferenceImages(t *testing.T) {
	if MaxReferenceImages != 6 {
		t.Errorf("MaxReferenceImages=%d want 6", MaxReferenceImages)
	}
}
