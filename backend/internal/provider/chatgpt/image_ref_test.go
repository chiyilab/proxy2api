package chatgpt

import (
	"context"
	"testing"
	"time"
)

// 参考图（sediment 附件）会被 SSE 回显的用户轮、助手轮 metadata.attachments 带进
// ID 收集。若不剔除，pollForImage 一见 sedimentID 就提前返回，把输入原图当产物。
// 这组测试钉死“参考图 id 必须被排除、且不能触发提前出图”的行为。

const (
	testRefID = "ref-sediment-001"
	// 匹配 realImageIDPattern：file_00000000 + 24 位十六进制。
	testGenID = "file_00000000a1b2c3d4e5f6a1b2c3d4e5f6"
)

func convWith(nodes ...map[string]any) map[string]any {
	mapping := map[string]any{}
	for i, n := range nodes {
		mapping[string(rune('a'+i))] = map[string]any{"message": n}
	}
	return map[string]any{"mapping": mapping}
}

func msg(role string, content, metadata map[string]any) map[string]any {
	return map[string]any{
		"author":   map[string]any{"role": role},
		"content":  content,
		"metadata": metadata,
	}
}

// 助手轮 metadata 回显参考图附件 + tool 轮给出真实产物：产物里不能含参考图 id。
func TestPollForImageExcludesInputRef(t *testing.T) {
	exclude := map[string]bool{testRefID: true}
	conv := convWith(
		msg("assistant",
			map[string]any{"content_type": "text", "parts": []any{"here you go"}},
			map[string]any{"attachments": []any{map[string]any{"asset_pointer": "sediment://" + testRefID}}}),
		msg("tool",
			map[string]any{"content_type": "multimodal_text", "parts": []any{
				map[string]any{"asset_pointer": "file-service://" + testGenID},
			}}, nil),
	)
	fetch := func(context.Context) (map[string]any, error) { return conv, nil }
	wait := func(context.Context, time.Duration) error { return nil }

	files, seds, err := pollForImageWith(context.Background(), nil, []string{testRefID}, exclude, fetch, wait)
	if err != nil {
		t.Fatalf("poll: %v", err)
	}
	if containsString(seds, testRefID) {
		t.Fatalf("输入参考图泄漏进 sedimentIDs: %v", seds)
	}
	if containsString(files, testRefID) {
		t.Fatalf("输入参考图泄漏进 fileIDs: %v", files)
	}
	if !containsString(files, testGenID) {
		t.Fatalf("真实产物 id 缺失: files=%v seds=%v", files, seds)
	}
}

// 只有参考图、没有真实产物时，不能把参考图当产物提前返回——应继续轮询直到预算耗尽。
func TestPollForImageRefOnlyDoesNotShortCircuit(t *testing.T) {
	exclude := map[string]bool{testRefID: true}
	conv := convWith(
		msg("assistant",
			map[string]any{"content_type": "text", "parts": []any{"ok"}},
			map[string]any{"attachments": []any{map[string]any{"asset_pointer": "sediment://" + testRefID}}}),
	)
	fetch := func(context.Context) (map[string]any, error) { return conv, nil }
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	wait := func(context.Context, time.Duration) error {
		cancel() // 首次等待即取消，模拟外层预算耗尽
		return ctx.Err()
	}

	files, seds, err := pollForImageWith(ctx, nil, []string{testRefID}, exclude, fetch, wait)
	if err == nil {
		t.Fatalf("仅参考图不应返回产物，却拿到 files=%v seds=%v", files, seds)
	}
}

// dropIDs 基本行为：空 exclude 原样返回；非空剔除命中项。
func TestDropIDs(t *testing.T) {
	ids := []string{"a", "b", "c"}
	if got := dropIDs(ids, nil); len(got) != 3 {
		t.Fatalf("空 exclude 应原样返回, got %v", got)
	}
	got := dropIDs([]string{"a", "b", "c"}, map[string]bool{"b": true})
	if containsString(got, "b") || len(got) != 2 {
		t.Fatalf("应剔除 b, got %v", got)
	}
}
