package store

import (
	"context"
	"fmt"
	"sync"

	"entgo.io/ent/dialect"
	entclient "github.com/Silentely/Repo-Sentinel/internal/store/ent"
)

type txCommitQueue struct {
	mu  sync.Mutex
	fns []func()
}

func (q *txCommitQueue) Defer(fn func()) {
	if q == nil || fn == nil {
		return
	}
	q.mu.Lock()
	q.fns = append(q.fns, fn)
	q.mu.Unlock()
}

func (q *txCommitQueue) Run() {
	if q == nil {
		return
	}
	q.mu.Lock()
	fns := append([]func(){}, q.fns...)
	q.fns = nil
	q.mu.Unlock()
	for _, fn := range fns {
		fn()
	}
}

type txDriverWrapper struct {
	dialectName string
	tx          dialect.Tx
}

func (w *txDriverWrapper) Exec(ctx context.Context, query string, args, v any) error {
	return w.tx.Exec(ctx, query, args, v)
}

func (w *txDriverWrapper) Query(ctx context.Context, query string, args, v any) error {
	return w.tx.Query(ctx, query, args, v)
}

func (w *txDriverWrapper) Tx(context.Context) (dialect.Tx, error) {
	return nopDialectTx{tx: w.tx}, nil
}

func (w *txDriverWrapper) Close() error { return nil }

func (w *txDriverWrapper) Dialect() string { return w.dialectName }

type nopDialectTx struct {
	tx dialect.Tx
}

func (n nopDialectTx) Exec(ctx context.Context, query string, args, v any) error {
	return n.tx.Exec(ctx, query, args, v)
}

func (n nopDialectTx) Query(ctx context.Context, query string, args, v any) error {
	return n.tx.Query(ctx, query, args, v)
}

func (n nopDialectTx) Commit() error { return nil }

func (n nopDialectTx) Rollback() error { return nil }

// WithTx 在同一事务绑定的 Store 上执行回调。
func (s *storeImpl) WithTx(ctx context.Context, callback func(Store) error) (err error) {
	if s.inTx {
		return fmt.Errorf("%w: %w", errDatabaseOperation, entclient.ErrTxStarted)
	}
	if s.driver == nil {
		return fmt.Errorf("%w: nil database driver", errDatabaseOperation)
	}
	dtx, err := s.driver.Tx(ctx)
	if err != nil {
		return fmt.Errorf("%w: %w", errDatabaseOperation, err)
	}
	txDrv := &txDriverWrapper{dialectName: s.driver.Dialect(), tx: dtx}
	txClient := entclient.NewClient(entclient.Driver(txDrv))
	hooks := &txCommitQueue{}

	txStore := newStore(txClient, txDrv, s.driverName, s.rawURL, s.pingFn, func() error { return nil })
	txStore.readClient = txClient
	txStore.inTx = true
	txStore.txParent = s
	txStore.txHooks = hooks
	// 事务作用域 Store 不读取/污染共享缓存；写入变更延后至 Commit 成功后统一失效。
	txStore.settingsCache = nil
	txStore.channelsCache = nil
	txStore.repoIDsCache = nil
	txStore.dashboardCache = nil

	defer func() {
		if recovered := recover(); recovered != nil {
			_ = dtx.Rollback()
			panic(recovered)
		}
	}()
	if err := callback(txStore); err != nil {
		_ = dtx.Rollback()
		return err
	}
	if err := dtx.Commit(); err != nil {
		return fmt.Errorf("%w: %w", errDatabaseOperation, err)
	}
	hooks.Run()
	return nil
}
