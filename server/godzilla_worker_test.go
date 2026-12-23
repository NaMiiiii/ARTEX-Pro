package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestGzWorkerCallKeepsWorkerOnCallerCancel(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/health" {
			w.WriteHeader(http.StatusOK)
			return
		}
		<-r.Context().Done()
	}))
	defer srv.Close()

	w := &gzWorker{baseURL: srv.URL}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if _, _, err := w.call(ctx, http.MethodGet, "/session/x/basics", nil); err == nil {
		t.Fatal("调用方取消后调用应返回错误")
	}
	w.mu.Lock()
	base := w.baseURL
	w.mu.Unlock()
	if base != srv.URL {
		t.Fatalf("调用方取消不应复位 worker，baseURL=%q", base)
	}
}

func TestGzWorkerCallResetsUnhealthyWorker(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	url := srv.URL
	srv.Close()

	w := &gzWorker{baseURL: url}
	if _, _, err := w.call(context.Background(), http.MethodGet, "/x", nil); err == nil {
		t.Fatal("worker 不可达时应返回错误")
	}
	w.mu.Lock()
	base := w.baseURL
	w.mu.Unlock()
	if base != "" {
		t.Fatalf("不可达 worker 应被复位，baseURL=%q", base)
	}
}
