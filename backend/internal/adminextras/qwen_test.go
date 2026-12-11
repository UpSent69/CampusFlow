package adminextras

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestReviewBatchesRespectLimitsAndKeepEveryReview(t *testing.T) {
	reviews := make([]reviewExcerpt, 23)
	for i := range reviews {
		reviews[i] = reviewExcerpt{
			Rating:        5,
			Advantages:    "понравилось мероприятие",
			Disadvantages: "добавить больше практики",
			Wishes:        "больше музыки",
		}
	}

	batches := reviewBatches(reviews)
	seen := 0
	for _, batch := range batches {
		if len(batch) > 8 {
			t.Fatalf("batch contains %d reviews; maximum is 8", len(batch))
		}
		seen += len(batch)
	}
	if seen != len(reviews) {
		t.Fatalf("batched %d of %d reviews", seen, len(reviews))
	}
}

func TestAnalyzeWithQwenRecoversWhenModelOmitsReportFields(t *testing.T) {
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat/completions" {
			t.Errorf("unexpected Qwen request path: %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{}"}}]}`))
	}))
	defer provider.Close()

	t.Setenv("QWEN_BASE_URL", provider.URL)
	t.Setenv("QWEN_MODEL", "qwen2.5:1.5b")
	reviews := []reviewExcerpt{{
		Rating:        5,
		Disadvantages: "Добавить больше практики",
		Wishes:        "Добавить басы",
	}}

	report, err := analyzeWithQwen(context.Background(), reviews)
	if err != nil {
		t.Fatalf("missing model fields should be recovered from source reviews: %v", err)
	}
	if report.Sentiment != "положительная" {
		t.Fatalf("fallback sentiment = %q, want positive from rating", report.Sentiment)
	}
	if report.Summary == "" {
		t.Fatal("fallback summary must not be empty")
	}
	if len(report.Themes) != 1 || report.Themes[0] != "Добавить басы" {
		t.Fatalf("themes did not preserve the source wish: %#v", report.Themes)
	}
	if len(report.Issues) != 1 || report.Issues[0] != "Добавить больше практики" {
		t.Fatalf("issues did not preserve the source disadvantage: %#v", report.Issues)
	}
}

func TestQwenPublicErrorExplainsTimeoutAndServerFailure(t *testing.T) {
	code, _ := qwenPublicError(context.DeadlineExceeded)
	if code != "qwen_timeout" {
		t.Fatalf("deadline error code = %q, want qwen_timeout", code)
	}

	code, message := qwenPublicError(&qwenHTTPError{StatusCode: http.StatusInternalServerError})
	if code != "qwen_server_error" {
		t.Fatalf("HTTP 500 error code = %q, want qwen_server_error", code)
	}
	if message == "" {
		t.Fatal("server error message must not be empty")
	}

	code, message = qwenPublicError(newQwenOutputError("missing sentiment field"))
	if code != "qwen_invalid_response" || !strings.Contains(message, "Qwen ответила") {
		t.Fatalf("invalid model output must not be reported as service unavailability: %q %q", code, message)
	}
}

func TestQwenPublicErrorKeepsModelNotFoundDistinct(t *testing.T) {
	code, _ := qwenPublicError(&qwenHTTPError{StatusCode: http.StatusNotFound})
	if code != "qwen_model_not_found" {
		t.Fatalf("HTTP 404 error code = %q, want qwen_model_not_found", code)
	}
}
