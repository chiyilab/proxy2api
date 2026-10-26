package flow

import "testing"

// 真实 batchexecute 响应：)]}' 头 + 长度行 + JSON 帧
const nzlxgBody = `)]}'

105
[["wrb.fr","nzlxg","[847,null,null,\"PAYGATE_TIER_ONE\"]",null,null,null,"generic"],["di",13],["af.httprm",12,"-6006433013930280356",2]]
25
[["e",4,null,null,140]]
`

func TestParseNZLXG(t *testing.T) {
	frames, err := ParseBatchResponse(nzlxgBody)
	if err != nil {
		t.Fatal(err)
	}
	payload, err := BatchPayload(frames, "nzlxg")
	if err != nil {
		t.Fatal(err)
	}
	n, ok := firstNumber(payload)
	if !ok || n != 847 {
		t.Fatalf("credits=%d ok=%v", n, ok)
	}
}

// 401 错误帧：没有 wrb.fr，BatchPayload 应报错
const errBody = `)]}'

104
[["er",null,null,null,null,401,null,null,null,16],["di",13],["af.httprm",12,"-6006433013930280356",2]]
`

func TestParseErrFrame(t *testing.T) {
	frames, err := ParseBatchResponse(errBody)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := BatchPayload(frames, "nzlxg"); err == nil {
		t.Fatal("expected error for missing payload")
	}
}
