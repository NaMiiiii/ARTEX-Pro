package server

import (
	"context"
	"errors"
	"log"
	"strconv"
	"strings"
	"time"

	"github.com/wpsec/ARTEX-local/sandbox"
)

// Startup orphan reconciliation (M6).
//
// The runner owns the per-task worker/egress containers and can list the task
// ids it holds (GET /v1/health → task_ids). After the panel starts it asks the
// runner once and destroys only the sandboxes whose task row no longer exists
// (deleted or archived). Existing tasks are never touched, task lifecycle and
// HTTP responses are unchanged, and a runner that is down only logs a line.
func (s *Server) reconcileSandboxOrphans() {
	if s == nil || s.sandboxClient == nil || s.m == nil || s.m.PG() == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	health, err := s.sandboxClient.Health(ctx)
	if err != nil {
		log.Printf("[sandbox] 启动孤儿对账跳过：runner 不可用: %v", err)
		return
	}
	if len(health.TaskIDs) == 0 {
		return
	}
	removed := 0
	for _, taskID := range health.TaskIDs {
		taskID = strings.TrimSpace(taskID)
		numID, err := strconv.ParseInt(taskID, 10, 64)
		if err != nil || numID <= 0 {
			// Panel task ids are numeric; anything else was not created by the
			// panel and is left alone.
			continue
		}
		alive, err := s.m.PG().TaskSandboxAlive(numID)
		if err != nil {
			log.Printf("[sandbox] 孤儿对账检查任务 %s 失败: %v", taskID, err)
			continue
		}
		if alive {
			continue
		}
		dctx, dcancel := context.WithTimeout(context.Background(), 30*time.Second)
		_, derr := s.sandboxClient.Delete(dctx, taskID)
		dcancel()
		if derr != nil && !errors.Is(derr, sandbox.ErrNotFound) {
			log.Printf("[sandbox] 清理孤儿沙箱 %s 失败: %v", taskID, derr)
			continue
		}
		removed++
	}
	if removed > 0 {
		log.Printf("[sandbox] 启动孤儿对账完成：清理 %d 个已不存在任务的沙箱", removed)
	}
}
