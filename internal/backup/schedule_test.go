package backup

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestNextDelay_BothDue(t *testing.T) {
	b, _, _, _ := newTestBackuper(t)
	delay := b.nextDelay(context.Background())
	assert.Equal(t, firstRunDelay, delay)
}

func TestNextDelay_DBDueSoon(t *testing.T) {
	b, meta, _, now := newTestBackuper(t)
	meta.set(metaKeyLastDB, now.Add(-23*time.Hour).Format(time.RFC3339))
	meta.set(metaKeyLastUploads, now.Add(-time.Hour).Format(time.RFC3339))

	delay := b.nextDelay(context.Background())
	assert.Equal(t, time.Hour, delay, "ближайшее событие — БД через 1 час")
}

func TestNextDelay_UploadsDueSoon(t *testing.T) {
	b, meta, _, now := newTestBackuper(t)
	meta.set(metaKeyLastDB, now.Add(-time.Hour).Format(time.RFC3339))
	meta.set(metaKeyLastUploads, now.Add(-167*time.Hour).Format(time.RFC3339))

	delay := b.nextDelay(context.Background())
	assert.Equal(t, time.Hour, delay, "ближайшее событие — uploads через 1 час")
}

func TestNextDelay_NothingDue(t *testing.T) {
	b, meta, _, now := newTestBackuper(t)
	meta.set(metaKeyLastDB, now.Format(time.RFC3339))
	meta.set(metaKeyLastUploads, now.Format(time.RFC3339))

	delay := b.nextDelay(context.Background())
	assert.Equal(t, 24*time.Hour, delay, "ближайшее — БД через 24 часа")
}

func TestNextDelay_UploadsDisabled(t *testing.T) {
	b, meta, _, now := newTestBackuper(t)
	b.cfg.Uploads = false
	meta.set(metaKeyLastDB, now.Add(-time.Hour).Format(time.RFC3339))

	delay := b.nextDelay(context.Background())
	assert.Equal(t, 23*time.Hour, delay, "учитывается только БД")
}

func TestAfterRun_Success(t *testing.T) {
	b, meta, _, now := newTestBackuper(t)
	meta.set(metaKeyLastDB, now.Format(time.RFC3339))
	meta.set(metaKeyLastUploads, now.Format(time.RFC3339))

	delay, fails := b.afterRun(context.Background(), nil, 2)
	assert.Equal(t, 0, fails, "успех сбрасывает счётчик ошибок")
	assert.Equal(t, 24*time.Hour, delay, "следующий запуск — по расписанию БД")
}

func TestAfterRun_Retry(t *testing.T) {
	b, _, _, _ := newTestBackuper(t)

	delay, fails := b.afterRun(context.Background(), errors.New("fail"), 0)
	assert.Equal(t, 1, fails)
	assert.Equal(t, retryDelay, delay, "первый повтор через час")

	delay, fails = b.afterRun(context.Background(), errors.New("fail"), 2)
	assert.Equal(t, 3, fails)
	assert.Equal(t, retryDelay, delay)

	delay, fails = b.afterRun(context.Background(), errors.New("fail"), 3)
	assert.Equal(t, 0, fails, "после трёх повторов счётчик сбрасывается")
	assert.Equal(t, firstRunDelay, delay)
}
