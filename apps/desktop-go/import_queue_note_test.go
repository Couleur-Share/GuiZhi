package main

// 导入队列：重复来源合并到现有任务时不得丢掉新入队的 userNote（附言）。
// Merging a duplicate source into an existing task must keep the new userNote.

import (
	"context"
	"testing"
)

func TestImportQueueMergeKeepsUserNote(t *testing.T) {
	f := newServerFixture(t, "", "", nil)
	// 暂停的独立队列：任务停留在 pending，抽取永不被调用
	q := newImportQueue(f.rt.Lib, nil, nil)
	q.Pause()
	ctx := context.Background()
	enqueue := func(url, note string) map[string]any {
		t.Helper()
		in := newObj()
		in.set("kind", "url")
		in.set("input", url)
		if note != "" {
			in.set("userNote", note)
		}
		tasks, err := q.Enqueue(ctx, jsArr{in})
		if err != nil || len(tasks) != 1 {
			t.Fatalf("入队失败：%v %v", tasks, err)
		}
		return tasks[0]
	}
	note := func(id string) string {
		q.mu.Lock()
		defer q.mu.Unlock()
		return q.userNotes[id]
	}

	// 首次无批注，重复来源带批注 → 合并后保留
	first := enqueue("https://example.com/merge-a", "")
	id := first["id"].(string)
	merged := enqueue("https://example.com/merge-a", "  第二次的附言  ")
	if merged["id"] != id {
		t.Fatalf("相同来源应合并到同一任务：%v vs %v", merged["id"], id)
	}
	if got := note(id); got != "第二次的附言" {
		t.Errorf("合并时应保留新附言，实际 %q", got)
	}

	// 已有批注时不覆盖
	second := enqueue("https://example.com/merge-b", "原批注")
	id2 := second["id"].(string)
	if merged2 := enqueue("https://example.com/merge-b", "后来者"); merged2["id"] != id2 {
		t.Fatal("相同来源应合并")
	}
	if got := note(id2); got != "原批注" {
		t.Errorf("已有批注不应被覆盖，实际 %q", got)
	}

	// 合并输入没有附言：不动现有批注
	enqueue("https://example.com/merge-b", "")
	if got := note(id2); got != "原批注" {
		t.Errorf("无附言的合并不应改动批注，实际 %q", got)
	}
}
