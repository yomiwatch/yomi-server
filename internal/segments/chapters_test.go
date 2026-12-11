package segments

import (
	"testing"

	"github.com/yomiwatch/yomi-server/internal/probe"
)

func TestFromChapters(t *testing.T) {
	got := FromChapters([]probe.Chapter{
		{StartS: 0, EndS: 90, Title: "Intro"},
		{StartS: 90, EndS: 1300, Title: "Chapter 2"},
		{StartS: 1300, EndS: 1400, Title: "End Credits"},
		{StartS: 1400, EndS: 1500, Title: "Chapter 3"},
	})
	if len(got) != 2 || got[0].Kind != KindIntro || got[1].Kind != KindCredits {
		t.Fatalf("got %+v", got)
	}
	for _, s := range got {
		if !s.Certain || s.Source != SourceChapters {
			t.Errorf("%+v", s)
		}
	}
	if got[0].EndS == nil || *got[0].EndS != 90 {
		t.Errorf("end %v", got[0].EndS)
	}
}

func TestFromChaptersTitles(t *testing.T) {
	cases := map[string]Kind{
		"  OPENING ": KindIntro, "01 - Intro": KindIntro, "Recap:": KindRecap, "Previously On": KindRecap,
		"Outro": KindCredits, "ED": KindCredits, "Next Time": KindPreview, "Introduction": "", "2. Ending": KindCredits,
	}
	for title, kind := range cases {
		got := FromChapters([]probe.Chapter{{StartS: 0, EndS: 10, Title: title}})
		if kind == "" {
			if len(got) != 0 {
				t.Errorf("%q matched", title)
			}
		} else if len(got) != 1 || got[0].Kind != kind {
			t.Errorf("%q: %+v", title, got)
		}
	}
}
