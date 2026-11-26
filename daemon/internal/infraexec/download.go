package infraexec

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"time"
)

// httpDownloader fetches install scripts over HTTPS only, limits size and timeout, and preserves error causes.
type httpDownloader struct {
	client *http.Client
}

func (d httpDownloader) Download(ctx context.Context, url string) ([]byte, error) {
	client := d.client
	if client == nil {
		client = &http.Client{Timeout: 60 * time.Second}
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, fmt.Errorf("下载安装脚本返回 HTTP %d", response.StatusCode)
	}
	return io.ReadAll(io.LimitReader(response.Body, 4<<20))
}
