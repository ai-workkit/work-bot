package main

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/ai-workkit/work-bot/recheck"
	"github.com/ai-workkit/work-bot/status"
)

// boardPath와 failedPath는 그날(KST) 게시할 파일이다. 하루에 둘 가운데 하나만 남긴다.
func boardPath(out string, at time.Time) string {
	return filepath.Join(out, "status-"+at.In(recheck.KST).Format(time.DateOnly)+".html")
}

func failedPath(out string, at time.Time) string {
	return filepath.Join(out, "status-"+at.In(recheck.KST).Format(time.DateOnly)+"-failed.html")
}

// writeOutage는 실패 알림을 새로 쓴다. 그날의 현황판을 이미 냈으면 쓰지 않는다.
func writeOutage(out string, o status.Outage) (err error) {
	switch _, err := os.Stat(boardPath(out, o.At)); {
	case err == nil:
		return nil
	case !errors.Is(err, fs.ErrNotExist):
		return err
	}
	data, err := o.HTML()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	// 게시하는 쪽이 쓰다 만 파일을 읽지 않게 이름을 바꿔 낸다. CreateTemp의 권한은 0600이다.
	f, err := os.CreateTemp(out, ".status-*")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, os.Remove(f.Name()))
		}
	}()
	if _, err := f.Write(data); err != nil {
		return errors.Join(err, f.Close())
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), failedPath(out, o.At))
}

// removeOutage는 다시 수집해 현황판을 낸 날의 실패 알림을 지운다.
func removeOutage(out string, at time.Time) error {
	if err := os.Remove(failedPath(out, at)); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}
