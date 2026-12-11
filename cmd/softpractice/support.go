package main

import (
	"context"
	"errors"
	"strings"

	"github.com/arthur-s/softpractice-cli/internal/learnercli"
)

const (
	supportContactMessageRU = "Если проблема повторяется, напишите на hello@softpractice.ru или в Telegram https://t.me/softpracticeru и укажите support ID."
	supportContactMessageEN = "If the problem persists, contact hello@softpractice.ru or https://t.me/softpracticeru with your support ID."
)

func supportContactMessage(ctx context.Context) string {
	return text(ctx, supportContactMessageRU, supportContactMessageEN)
}

func messageIncludesSupportContact(message string) bool {
	lower := strings.ToLower(message)
	return strings.Contains(lower, "t.me/") ||
		strings.Contains(lower, "softpractice.ru") ||
		strings.Contains(lower, "@")
}

type supportHintError struct {
	err  error
	hint string
}

func (e supportHintError) Error() string {
	return e.err.Error() + "\n" + e.hint
}

func (e supportHintError) Unwrap() error {
	return e.err
}

// withSupportHint appends a localized support contact hint to 5xx HTTP errors
// when the server message does not already include one (for example, proxy
// gateway errors or older servers).
func withSupportHint(ctx context.Context, err error) error {
	if err == nil {
		return nil
	}
	var httpErr *learnercli.HTTPError
	if errors.As(err, &httpErr) && httpErr.Status >= 500 && !messageIncludesSupportContact(httpErr.Message) {
		return supportHintError{err: err, hint: supportContactMessage(ctx)}
	}
	return err
}
