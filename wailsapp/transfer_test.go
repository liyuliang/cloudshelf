package main

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// TestParallelRunLimitsConcurrency 验证四路限流确实生效且错误按任务下标归位。
func TestParallelRunLimitsConcurrency(t *testing.T) {
	var cur int32
	var peak int32
	var mu sync.Mutex

	const n = 12
	errs := parallelRun(n, maxConcurrent, func(i int) error {
		c := atomic.AddInt32(&cur, 1)
		mu.Lock()
		if c > peak {
			peak = c
		}
		mu.Unlock()
		time.Sleep(5 * time.Millisecond)
		atomic.AddInt32(&cur, -1)
		if i == 7 {
			return errors.New("boom")
		}
		return nil
	})

	mu.Lock()
	gotPeak := peak
	mu.Unlock()
	if gotPeak > maxConcurrent {
		t.Fatalf("并发峰值 = %d，超过上限 %d", gotPeak, maxConcurrent)
	}
	if gotPeak < 2 {
		t.Fatalf("并发峰值 = %d，任务似乎没有真正并行", gotPeak)
	}
	if len(errs) != n {
		t.Fatalf("错误切片长度 = %d，期望 %d", len(errs), n)
	}
	fails := 0
	for i, e := range errs {
		if e != nil {
			fails++
			if i != 7 {
				t.Fatalf("错误出现在非预期下标 %d: %v", i, e)
			}
		}
	}
	if fails != 1 {
		t.Fatalf("失败任务数 = %d，期望 1", fails)
	}
	if cur != 0 {
		t.Fatalf("仍有 %d 个任务未退出", cur)
	}
}

// TestRunTransfersCancel 验证单任务取消（CancelTransfer）能立即中止对应传输而不影响其余任务。
func TestRunTransfersCancel(t *testing.T) {
	app := NewApp()
	items := []TransferItemDTO{
		{ID: "t1", Name: "fast.bin"},
		{ID: "t2", Name: "slow.bin"},
	}

	started := make(chan struct{})
	res := app.runTransfers(items, func(ctx context.Context, it TransferItemDTO, _ func(int64, int64)) error {
		if it.ID == "t1" {
			return nil
		}
		close(started)
		go func() {
			<-started
			app.CancelTransfer("t2")
		}()
		<-ctx.Done()
		return ctx.Err()
	})

	if res.Total != 2 || res.Success != 1 || res.Failed != 1 {
		t.Fatalf("unexpected result: %+v", res)
	}
	if len(res.Errors) != 0 {
		t.Fatalf("取消不应计入失败错误消息: %v", res.Errors)
	}
}

// TestCopyMoveObjectsThroughRunTransfers 验证 CopyObjects / MoveObjects 经由 runTransfers 执行，支持多任务与错误汇总。
func TestCopyMoveObjectsThroughRunTransfers(t *testing.T) {
	app := NewApp()
	items := []TransferItemDTO{
		{ID: "c1", Name: "[复制] a.txt", Key: "dir/a.txt"},
		{ID: "c2", Name: "[复制] b.txt", Key: "dir/b.txt"},
	}

	// 同目录复制（srcKey == dstKey）应在无网络调用的情况下直接成功
	res, err := app.CopyObjects(AccountDTO{}, "bucket", items, "dir")
	if err != nil {
		t.Fatalf("CopyObjects returned unexpected error: %v", err)
	}
	if res.Total != 2 || res.Success != 2 || res.Failed != 0 {
		t.Fatalf("unexpected copy result: %+v", res)
	}

	// 同目录移动（srcKey == dstKey）也应经由 runTransfers 正常返回成功
	mvRes, err := app.MoveObjects(AccountDTO{}, "bucket", items, "dir/")
	if err != nil {
		t.Fatalf("MoveObjects returned unexpected error: %v", err)
	}
	if mvRes.Total != 2 || mvRes.Success != 2 || mvRes.Failed != 0 {
		t.Fatalf("unexpected move result: %+v", mvRes)
	}
}
