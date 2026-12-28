// Package navigator moves through the Stremio window like a TV remote.
package navigator

import (
	"context"
	_ "embed"
	"fmt"

	"stremio-remote/internal/contract"
)

//go:embed page.js
var pageScript string

var keys = map[string]contract.Key{
	"up":    {Name: "ArrowUp", Code: 38},
	"down":  {Name: "ArrowDown", Code: 40},
	"left":  {Name: "ArrowLeft", Code: 37},
	"right": {Name: "ArrowRight", Code: 39},
	"enter": {Name: "Enter", Code: 13, Text: "\r"},
}

// Service implements contract.Navigator.
type Service struct {
	ev      contract.Evaluator
	presser contract.KeyPresser
}

var _ contract.Navigator = (*Service)(nil)

func New(ev contract.Evaluator, presser contract.KeyPresser) *Service {
	return &Service{ev: ev, presser: presser}
}

// Press sends one key. When nothing is highlighted yet, the first press only shows the highlight.
func (s *Service) Press(ctx context.Context, name string) error {
	if name == "back" || name == "home" {
		_, err := s.call(ctx, name)
		return err
	}
	key, ok := keys[name]
	if !ok {
		return fmt.Errorf("unknown key: %w", contract.ErrInvalid)
	}
	highlighted, err := s.call(ctx, "highlight")
	if err != nil || highlighted {
		return err
	}
	if err := s.presser.PressKey(ctx, key); err != nil {
		return fmt.Errorf("press %s: %w", name, err)
	}
	return nil
}

func (s *Service) call(ctx context.Context, op string) (highlighted bool, err error) {
	var reply struct {
		Highlighted bool `json:"highlighted"`
	}
	if err := s.ev.Eval(ctx, pageScript, op, &reply); err != nil {
		return false, fmt.Errorf("navigate %s: %w", op, err)
	}
	return reply.Highlighted, nil
}
