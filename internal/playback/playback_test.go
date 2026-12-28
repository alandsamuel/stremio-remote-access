package playback

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"stremio-remote/internal/contract"
)

type fakeEvaluator struct {
	reply string
	err   error
	calls int
	fn    string
	arg   string
}

func (f *fakeEvaluator) Eval(_ context.Context, fn string, arg, out any) error {
	f.calls++
	f.fn = fn
	raw, err := json.Marshal(arg)
	if err != nil {
		return err
	}
	f.arg = string(raw)
	if f.err != nil {
		return f.err
	}
	return json.Unmarshal([]byte(f.reply), out)
}

func command(name, value string) contract.Command {
	return contract.Command{Name: name, Value: json.RawMessage(value)}
}

func TestDoSendsExactPayload(t *testing.T) {
	tests := []struct{ name, value, want string }{
		{"pause", `true`, `{"op":"pause","value":true}`},
		{"pause", `false`, `{"op":"pause","value":false}`},
		{"seek", `0`, `{"op":"seek","value":0}`},
		{"seek", `12.5`, `{"op":"seek","value":12.5}`},
		{"volume", `0`, `{"op":"volume","value":0}`},
		{"volume", `200`, `{"op":"volume","value":200}`},
		{"mute", `true`, `{"op":"mute","value":true}`},
		{"fullscreen", `false`, `{"op":"fullscreen","value":false}`},
		{"audio", `"EMBEDDED_2"`, `{"op":"audio","value":"EMBEDDED_2"}`},
		{"subtitle", `"addon_1"`, `{"op":"subtitle","value":"addon_1"}`},
		{"subtitle", `""`, `{"op":"subtitle","value":""}`},
	}
	for _, tt := range tests {
		t.Run(tt.name+tt.value, func(t *testing.T) {
			ev := &fakeEvaluator{reply: `{"status":"ok"}`}
			if err := New(ev).Do(context.Background(), command(tt.name, tt.value)); err != nil {
				t.Fatal(err)
			}
			if ev.arg != tt.want {
				t.Errorf("arg = %s, want %s", ev.arg, tt.want)
			}
			if ev.fn != pageScript {
				t.Error("script was changed before sending")
			}
		})
	}
}

func TestDoRejectsBadValuesWithoutCallingThePage(t *testing.T) {
	tests := []struct{ name, value string }{
		{"seek", `-1`}, {"seek", `NaN`}, {"seek", `Infinity`}, {"seek", `1e999`}, {"seek", `"5"`}, {"seek", `null`}, {"seek", ``},
		{"volume", `-0.1`}, {"volume", `200.1`}, {"volume", `NaN`}, {"volume", `null`}, {"volume", `true`},
		{"pause", `1`}, {"pause", `"true"`}, {"pause", `null`}, {"mute", `null`}, {"fullscreen", `{}`},
		{"audio", `""`}, {"audio", `1`}, {"audio", `null`}, {"subtitle", `null`}, {"subtitle", `["a"]`},
		{"state", `null`}, {"", `true`}, {"quit", `true`},
	}
	for _, tt := range tests {
		t.Run(tt.name+tt.value, func(t *testing.T) {
			ev := &fakeEvaluator{reply: `{"status":"ok"}`}
			err := New(ev).Do(context.Background(), command(tt.name, tt.value))
			if !errors.Is(err, contract.ErrInvalid) {
				t.Errorf("err = %v, want ErrInvalid", err)
			}
			if ev.calls != 0 {
				t.Error("page was called")
			}
		})
	}
}

func TestDoMapsPageStatus(t *testing.T) {
	for status, want := range map[string]error{
		"idle": contract.ErrNotFound, "invalid": contract.ErrInvalid, "unsupported": contract.ErrUnsupported,
	} {
		ev := &fakeEvaluator{reply: `{"status":"` + status + `"}`}
		if err := New(ev).Do(context.Background(), command("subtitle", `"x"`)); !errors.Is(err, want) {
			t.Errorf("%s: err = %v, want %v", status, err, want)
		}
	}
	if err := New(&fakeEvaluator{reply: `{}`}).Do(context.Background(), command("pause", `true`)); err == nil {
		t.Error("a reply without a status must be an error")
	}
}

func TestEvaluatorErrorsPassThrough(t *testing.T) {
	service := New(&fakeEvaluator{err: contract.ErrUnavailable})
	if _, err := service.State(context.Background()); !errors.Is(err, contract.ErrUnavailable) {
		t.Errorf("State err = %v", err)
	}
	if err := service.Do(context.Background(), command("pause", `true`)); !errors.Is(err, contract.ErrUnavailable) {
		t.Errorf("Do err = %v", err)
	}
}

func TestStateDecodesReply(t *testing.T) {
	ev := &fakeEvaluator{reply: `{"status":"ok","title":"Show","videoId":"tt1:1:2","season":1,"episode":2,"paused":true,"buffering":true,
		"position":12.5,"duration":100,"volume":150,"muted":true,"fullscreen":true,
		"audio":[{"id":"EMBEDDED_1","lang":"eng","language":"English","label":"5.1","origin":"EMBEDDED","selected":true}],
		"embedded":[],"addon":[{"id":"addon_1","lang":"eng","language":"English","label":"","origin":"Subs","selected":true}]}`}
	got, err := New(ev).State(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := contract.State{
		Active: true, Title: "Show", VideoID: "tt1:1:2", Season: 1, Episode: 2, Paused: true, Buffering: true,
		Position: 12.5, Duration: 100, Volume: 150, Muted: true, Fullscreen: true,
		Audio:     []contract.Track{{ID: "EMBEDDED_1", Lang: "eng", Label: "5.1", Source: contract.SourceEmbedded, Selected: true}},
		Subtitles: []contract.Track{{ID: "addon_1", Lang: "eng", Source: contract.SourceAddon, Addon: "Subs", Selected: true}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
	if ev.arg != `{"op":"state","value":null}` {
		t.Errorf("arg = %s", ev.arg)
	}
}

func TestStateWithMissingFields(t *testing.T) {
	for reply, active := range map[string]bool{`{"status":"ok"}`: true, `{"status":"ok","title":null,"audio":null}`: true, `{"status":"idle"}`: false} {
		got, err := New(&fakeEvaluator{reply: reply}).State(context.Background())
		if err != nil {
			t.Fatalf("%s: %v", reply, err)
		}
		if got.Active != active {
			t.Errorf("%s: active = %v", reply, got.Active)
		}
		if got.Audio == nil || got.Subtitles == nil {
			t.Errorf("%s: track lists must encode as [], not null", reply)
		}
	}
}

func TestStateUnsupported(t *testing.T) {
	if _, err := New(&fakeEvaluator{reply: `{"status":"unsupported"}`}).State(context.Background()); !errors.Is(err, contract.ErrUnsupported) {
		t.Errorf("err = %v", err)
	}
}

func ids(tracks []contract.Track) string {
	var out []string
	for _, t := range tracks {
		out = append(out, t.ID)
	}
	return strings.Join(out, " ")
}

func labels(tracks []contract.Track) []string {
	var out []string
	for _, t := range tracks {
		out = append(out, t.Label)
	}
	return out
}

func TestAudioOrder(t *testing.T) {
	got := displayTracks([]pageTrack{
		{ID: "none"}, {ID: "spa", Lang: "spa", Language: "Spanish"}, {ID: "jpn", Lang: "jpn", Language: "Japanese"},
		{ID: "ger", Lang: "ger", Language: "German"}, {ID: "eng", Lang: "eng", Language: "English"}, {ID: "und", Lang: "und"},
		{ID: "chi", Lang: "chi", Language: "Chinese"}, {ID: "enUS", Lang: "en-US", Language: "English"},
		{ID: "ptBR", Lang: "pt-BR", Language: "Portuguese"}, {ID: "por", Lang: "por", Language: "Portuguese"},
		{ID: "JA", Lang: "JA", Language: "Japanese"}, {ID: "en", Lang: "en", Language: "English"}, {ID: "enm", Lang: "enm", Language: "Middle English"},
	}, nil)
	want := "eng enUS en jpn JA chi ger enm ptBR por spa none und"
	if ids(got) != want {
		t.Errorf("order = %s\nwant    %s", ids(got), want)
	}
}

func TestSubtitleOrder(t *testing.T) {
	got := displayTracks(
		[]pageTrack{{ID: "e-fr", Lang: "fr-CA", Language: "French"}, {ID: "e-none"}, {ID: "e-ja", Lang: "ja"}, {ID: "e-ar", Lang: "ara", Language: "Arabic"}, {ID: "e-en", Lang: "en"}},
		[]pageTrack{{ID: "a-spa", Lang: "spa", Language: "Spanish"}, {ID: "a-jpn", Lang: "jpn"}, {ID: "a-none"}, {ID: "a-eng", Lang: "eng"}, {ID: "a-dan", Lang: "dan", Language: "Danish"}},
	)
	want := "e-en e-ja e-ar e-fr e-none a-eng a-jpn a-dan a-spa a-none"
	if ids(got) != want {
		t.Errorf("order = %s\nwant    %s", ids(got), want)
	}
}

func TestSameLanguageKeepsFileOrderAndDistinctLabels(t *testing.T) {
	got := displayTracks([]pageTrack{
		{ID: "1", Lang: "eng", Label: "Forced"}, {ID: "2", Lang: "en", Label: "SDH"}, {ID: "3", Lang: "eng", Label: "SDH"},
		{ID: "4", Lang: "eng", Label: "SDH (2)"}, {ID: "5", Lang: "eng", Label: "Commentary"}, {ID: "6", Lang: "eng"}, {ID: "7", Lang: "eng"},
		{ID: "8", Lang: "jpn"},
	}, []pageTrack{
		{ID: "9", Lang: "eng", Origin: "A"}, {ID: "10", Lang: "eng", Origin: "B"},
	})
	if want := "1 2 3 4 5 6 7 8 9 10"; ids(got) != want {
		t.Errorf("order = %s, want %s", ids(got), want)
	}
	want := []string{"Forced", "SDH", "SDH (3)", "SDH (2)", "Commentary", "Track 1", "Track 2", "", "", ""}
	if !reflect.DeepEqual(labels(got), want) {
		t.Errorf("labels = %q\nwant     %q", labels(got), want)
	}
}

func TestDisplayTracksLeavesInputAlone(t *testing.T) {
	in := []pageTrack{{ID: "a", Lang: "spa"}, {ID: "b", Lang: "eng"}, {ID: "c", Lang: "eng"}}
	displayTracks(in, nil)
	if in[0].ID != "a" || in[1].Label != "" {
		t.Errorf("input changed: %+v", in)
	}
}
