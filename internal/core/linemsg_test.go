package core

import (
	"encoding/json"
	"testing"

	"loungechat/internal/store"
)

func TestLineMsg(t *testing.T) {
	for text, want := range map[string]string{
		joinText("c@host", "Caz", "Carol C"): `"nick":"carol","text":"c@host","account":"Caz","realname":"Carol C"}`,
		joinText("c@host", "*", "Carol C"):   `"nick":"carol","text":"c@host","realname":"Carol C"}`,
		joinText("c@host", "", ""):           `"nick":"carol","text":"c@host"}`,
	} {
		m := &store.Message{Type: "join", Nick: "carol", Text: text}
		got, err := json.Marshal(lineMsg(m))
		if want = `{"id":0,"bufferId":0,"time":0,"type":"join",` + want; err != nil || string(got) != want {
			t.Errorf("%s, want %s (%v)", got, want, err)
		}
		if m.Text != text {
			t.Error("the stored line changed")
		}
	}
}
