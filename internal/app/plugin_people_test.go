package app

import (
	"fmt"
	"slices"
	"testing"

	"douyin/internal/plugin"
)

func TestNoteSegsCache(t *testing.T) {
	t.Parallel()
	p := &pluginApp{id: "zhihu"}
	text := "你好 [微笑] 世界"

	// Without emojis loaded, text parses as a single text segment and caches.
	got1 := p.noteSegs(text, nil)
	wantPlain := []noteSeg{{kind: noteSegText, text: text}}
	if !slices.Equal(got1, wantPlain) {
		t.Fatalf("plain segs = %+v, want %+v", got1, wantPlain)
	}
	got2 := p.noteSegs(text, nil)
	if !slices.Equal(got2, wantPlain) || &got1[0] != &got2[0] {
		t.Fatalf("expected cached slice reuse: got1=%p got2=%p", &got1[0], &got2[0])
	}

	// Loading emojis invalidates the cache and parses emoji segments.
	p.wf.emojis = map[string]string{"[微笑]": "https://example.com/smile.png"}
	got3 := p.noteSegs(text, nil)
	wantEmoji := []noteSeg{
		{kind: noteSegText, text: "你好 "},
		{kind: noteSegEmoji, text: "[微笑]", url: "https://example.com/smile.png"},
		{kind: noteSegText, text: " 世界"},
	}
	if !slices.Equal(got3, wantEmoji) {
		t.Fatalf("emoji segs = %+v, want %+v", got3, wantEmoji)
	}
	got4 := p.noteSegs(text, nil)
	if !slices.Equal(got4, wantEmoji) || &got3[0] != &got4[0] {
		t.Fatalf("expected cached emoji slice reuse: got3=%p got4=%p", &got3[0], &got4[0])
	}

	// Clearing emojis invalidates the cache again.
	p.wf.emojis = nil
	got5 := p.noteSegs(text, nil)
	if !slices.Equal(got5, wantPlain) {
		t.Fatalf("after clearing emojis: got %+v, want %+v", got5, wantPlain)
	}

	// Non-empty @mention lists bypass the cache.
	mentionText := "回复 @小明 你好"
	plainMention := p.noteSegs(mentionText, nil)
	withAt := p.noteSegs(mentionText, []plugin.NoteUser{{ID: "u1", Name: "小明"}})
	wantAt := []noteSeg{
		{kind: noteSegText, text: "回复 "},
		{kind: noteSegAt, text: "@小明", user: plugin.NoteUser{ID: "u1", Name: "小明"}},
		{kind: noteSegText, text: " 你好"},
	}
	if !slices.Equal(withAt, wantAt) {
		t.Fatalf("mention segs = %+v, want %+v", withAt, wantAt)
	}
	if !slices.Equal(p.noteSegs(mentionText, nil), plainMention) {
		t.Fatalf("mention call polluted no-mention cache")
	}

	// Cache stays bounded at noteSegCacheCap.
	for i := range noteSegCacheCap + 32 {
		p.noteSegs(fmt.Sprintf("paragraph %d", i), nil)
	}
	if len(p.noteSegsCache.items) > noteSegCacheCap {
		t.Fatalf("cache size %d exceeded cap %d", len(p.noteSegsCache.items), noteSegCacheCap)
	}
}
