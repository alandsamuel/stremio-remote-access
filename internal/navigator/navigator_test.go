package navigator

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"stremio-remote/internal/contract"
)

type fakePage struct {
	reply  string
	err    error
	keyErr error
	log    []string
}

func (f *fakePage) Eval(_ context.Context, _ string, arg, out any) error {
	f.log = append(f.log, "page "+arg.(string))
	if f.err != nil {
		return f.err
	}
	return json.Unmarshal([]byte(f.reply), out)
}

func (f *fakePage) PressKey(_ context.Context, key contract.Key) error {
	f.log = append(f.log, "key "+key.Name)
	return f.keyErr
}

func TestPress(t *testing.T) {
	for _, tc := range []struct {
		key, reply string
		want       []string
	}{
		{"down", `{"highlighted":false}`, []string{"page highlight", "key ArrowDown"}},
		{"enter", `{"highlighted":false}`, []string{"page highlight", "key Enter"}},
		// Nothing was highlighted: Enter must not open something the user has not seen yet.
		{"enter", `{"highlighted":true}`, []string{"page highlight"}},
		{"back", `{}`, []string{"page back"}},
		{"home", `{}`, []string{"page home"}},
	} {
		page := &fakePage{reply: tc.reply}
		if err := New(page, page).Press(t.Context(), tc.key); err != nil || !slices.Equal(page.log, tc.want) {
			t.Errorf("%s: %v, log %q", tc.key, err, page.log)
		}
	}
}

func TestPressErrors(t *testing.T) {
	page := &fakePage{err: contract.ErrUnavailable}
	if err := New(page, page).Press(t.Context(), "up"); !errors.Is(err, contract.ErrUnavailable) || len(page.log) != 1 {
		t.Fatalf("got %v, log %q", err, page.log)
	}
	page = &fakePage{reply: `{}`, keyErr: contract.ErrUnavailable}
	if err := New(page, page).Press(t.Context(), "up"); !errors.Is(err, contract.ErrUnavailable) {
		t.Fatalf("got %v", err)
	}
	page = &fakePage{}
	for _, key := range []string{"", "F5", "ArrowUp", "highlight"} {
		if err := New(page, page).Press(t.Context(), key); !errors.Is(err, contract.ErrInvalid) {
			t.Errorf("%q: got %v", key, err)
		}
	}
	if len(page.log) != 0 {
		t.Fatalf("unknown keys reached the page: %q", page.log)
	}
}
