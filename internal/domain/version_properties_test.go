package domain

import "testing"

func chapters(titles ...string) []MediaChapter {
	var list []MediaChapter
	for i, title := range titles {
		list = append(list, MediaChapter{StartMs: int64(i) * 300_000, Title: title})
	}
	return list
}

func TestVersionPropertiesSame(t *testing.T) {
	for _, c := range []struct {
		name string
		a, b VersionProperties
		want bool
	}{
		{"名前つきチャプターが同じ時刻", VersionProperties{Chapters: chapters("Opening", "Part A", "Ending")},
			VersionProperties{Chapters: chapters("Opening", "Part A", "Ending")}, true},
		{"番号だけのチャプターが同じ時刻", VersionProperties{Chapters: chapters("Chapter 1", "Chapter 2", "Chapter 3")},
			VersionProperties{Chapters: chapters("1", "2", "3")}, false},
		{"番号違いだけの名前", VersionProperties{Chapters: chapters("チャプター 1", "チャプター 2", "チャプター 3")},
			VersionProperties{Chapters: chapters("チャプター 1", "チャプター 2", "チャプター 3")}, false},
		{"チャプターの数が違う", VersionProperties{Chapters: chapters("A", "B", "C")},
			VersionProperties{Chapters: chapters("A", "B", "C", "D")}, false},
		{"録画日時が一致", VersionProperties{RecordedAt: "2024-01-01T00:00:00Z"},
			VersionProperties{RecordedAt: "2024-01-01T00:00:00Z"}, true},
		// Re-encoding often rewrites creation_time, so a difference says nothing.
		{"録画日時が違う", VersionProperties{RecordedAt: "2024-01-01T00:00:00Z"},
			VersionProperties{RecordedAt: "2025-01-01T00:00:00Z"}, false},
		{"埋め込みタイトルが一致", VersionProperties{EmbeddedTitle: "Summer Trip"},
			VersionProperties{EmbeddedTitle: "summer trip"}, false},
		{"決まり文句のタイトル", VersionProperties{EmbeddedTitle: "Untitled"},
			VersionProperties{EmbeddedTitle: "Untitled"}, false},
		{"長さだけ", VersionProperties{DurationMs: 60_000}, VersionProperties{DurationMs: 60_400}, false},
	} {
		if got := VersionPropertiesSame(CompareVersionProperties(c.a, c.b)); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}
