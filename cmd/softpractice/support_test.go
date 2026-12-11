package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/arthur-s/softpractice-cli/internal/learnercli"
)

func TestWithSupportHintAppendsLocalizedHintWithoutDuplication(t *testing.T) {
	enCtx := withSettings(context.Background(), runtimeSettings{Language: languageEnglish})
	ruCtx := withSettings(context.Background(), runtimeSettings{Language: languageRussian})

	t.Run("5xx without contact appends English hint by default", func(t *testing.T) {
		base := fmt.Errorf("submit /repo: %w", &learnercli.HTTPError{
			Status:    500,
			Code:      "internal_error",
			SupportID: "7f2c75e9-c862-4a7e-80f8-d7a59ea554e2",
			Message:   "Internal server error.",
		})
		wrapped := withSupportHint(enCtx, base)
		if !strings.Contains(wrapped.Error(), supportContactMessageEN) {
			t.Fatalf("wrapped error = %q, want English support hint", wrapped.Error())
		}
		var httpErr *learnercli.HTTPError
		if !errors.As(wrapped, &httpErr) || httpErr.Status != 500 {
			t.Fatalf("wrapped error lost *learnercli.HTTPError unwrap: %v", wrapped)
		}
	})

	t.Run("5xx without contact appends Russian hint for --lang ru", func(t *testing.T) {
		base := &learnercli.HTTPError{
			Status:    503,
			Code:      "service_unavailable",
			SupportID: "7f2c75e9-c862-4a7e-80f8-d7a59ea554e2",
			Message:   "Service unavailable.",
		}
		wrapped := withSupportHint(ruCtx, base)
		if !strings.Contains(wrapped.Error(), supportContactMessageRU) {
			t.Fatalf("wrapped error = %q, want Russian support hint", wrapped.Error())
		}
	})

	t.Run("5xx already containing contact does not duplicate", func(t *testing.T) {
		base := &learnercli.HTTPError{
			Status:    500,
			Code:      "internal_error",
			SupportID: "7f2c75e9-c862-4a7e-80f8-d7a59ea554e2",
			Message:   "Internal server error. " + supportContactMessageEN,
		}
		got := withSupportHint(enCtx, base).Error()
		if strings.Count(got, "hello@softpractice.ru") != 1 {
			t.Fatalf("support hint duplicated: %q", got)
		}
	})

	t.Run("4xx error does not append support hint", func(t *testing.T) {
		base := &learnercli.HTTPError{
			Status:  422,
			Code:    "validation_failed",
			Message: "Commit is not a Git object id.",
		}
		if got := withSupportHint(enCtx, base).Error(); strings.Contains(got, "hello@softpractice.ru") {
			t.Fatalf("4xx error unexpectedly received support hint: %q", got)
		}
	})
}

func TestWriteEvaluationMarkdownPrintsLocalizedSupportHintForTechnicalFailure(t *testing.T) {
	payload := machineEvaluationResult{
		Outcome:      evaluationReady,
		SubmissionID: "sub-1",
		Attempt:      1,
		MaxAttempts:  3,
		Result: &machineResult{
			Status: "technical_failure",
			TechnicalError: &machineTechnicalError{
				ErrorCode: "review_unavailable",
				Stage:     "review",
				SupportID: "666b254f-c701-4e23-a64c-aee9d38e4d91",
			},
		},
	}

	for _, tc := range []struct {
		name string
		lang language
		want string
	}{
		{name: "en", lang: languageEnglish, want: supportContactMessageEN},
		{name: "ru", lang: languageRussian, want: supportContactMessageRU},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			ctx := withSettings(context.Background(), runtimeSettings{Language: tc.lang})
			writeEvaluationMarkdown(ctx, &out, payload)
			rendered := out.String()
			if !strings.Contains(rendered, "666b254f-c701-4e23-a64c-aee9d38e4d91") {
				t.Fatalf("support ID missing from output:\n%s", rendered)
			}
			if !strings.Contains(rendered, tc.want) {
				t.Fatalf("localized support message missing:\ngot:\n%s\nwant substring: %q", rendered, tc.want)
			}
		})
	}
}
