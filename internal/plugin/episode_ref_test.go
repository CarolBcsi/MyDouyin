package plugin

import "testing"

func TestEpisodeRefString(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		season, number int
		name, want     string
	}{
		{1, 1, "事故", "第1季 第1集 事故"},
		{1, 1, "第 1 集", "第1季 第1集"},
		{2, 12, "第十二集", "第2季 第12集"},
		{1, 3, "Episode 3", "第1季 第3集"},
		{1, 3, "S01E03", "第1季 第3集"},
		{1, 3, "3", "第1季 第3集"},
		{1, 3, "第3集 事故", "第1季 第3集 事故"},
		{NoSeason, 1, "", "第1集"},
		{0, 2, "花絮", "特别篇 第2集 花絮"},
		{1, 0, "花絮", "第1季 花絮"},
		// Names that only look like the number.
		{1, 3, "第 4 集", "第1季 第3集 第 4 集"},
		{1, 7, "7天", "第1季 第7集 7天"},
		{1, 1, "第1集团军", "第1季 第1集 第1集团军"},
	} {
		if got := (EpisodeRef{tc.season, tc.number, tc.name}).String(); got != tc.want {
			t.Errorf("%d/%d %q = %q, want %q", tc.season, tc.number, tc.name, got, tc.want)
		}
	}
}

// What earlier versions stored reads like what this one writes; other
// plugins' titles stay as they are.
func TestEpisodeTitle(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ work, title, want string }{
		{"兰香如故", "E01 第 1 集 · 35%", "第1集"},
		{"漫长的季节", "E03 事故 · 已看", "第3集 事故"},
		{"兰香如故", "兰香如故 S01E12 第 12 集", "第1季 第12集"},
		{"兰香如故", "S02E01 · 新的开始 · 35%", "第2季 第1集 新的开始"},
		{"兰香如故", "第1季 第1集 事故", "第1季 第1集 事故"},
		{"舒马赫1994", "舒马赫1994 · 35%", ""},
		{"凡人修仙传", "第12话 初入", "第12话 初入"},
		{"沙丘", "沙丘 番外", "沙丘 番外"},
	} {
		if got := EpisodeTitle(tc.work, tc.title); got != tc.want {
			t.Errorf("EpisodeTitle(%q, %q) = %q, want %q", tc.work, tc.title, got, tc.want)
		}
	}
}
