// Package network собирает HTTP-клиент для Telegram API. Если задан
// PROXY_URL — весь трафик идёт через прокси (SOCKS5 или HTTP); если
// пусто — работаем напрямую.
package network

import (
	"fmt"
	"net"
	"net/http"
	"net/url"
	"time"

	"go.uber.org/zap"
)

// NewHTTPClient создаёт HTTP-клиент с поддержкой прокси и повторами на 429.
// Пустой proxyURL — обычный клиент; заданный поддерживает socks5:// и http://.
// Опциональный counters включает подсчёт 429 и сетевых ошибок.
func NewHTTPClient(proxyURL string, log *zap.Logger, counters ...*NetworkCounters) (*http.Client, error) {
	transport := &http.Transport{
		// Таймаут рукопожатия TLS: защита от «зависшего» прокси.
		TLSHandshakeTimeout: 15 * time.Second,

		// Ожидание заголовков ответа после отправки запроса.
		ResponseHeaderTimeout: 60 * time.Second,

		// Держим idle-соединения: экономит TLS-рукопожатия.
		IdleConnTimeout: 120 * time.Second,

		// Сколько ждать установки TCP-соединения (включая прокси).
		DialContext: (&net.Dialer{
			Timeout:   30 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,

		// Пул idle-соединений: у Telegram один хост, поэтому
		// MaxIdleConnsPerHost решает больше, чем общий лимит.
		MaxIdleConns:        100,
		MaxIdleConnsPerHost: 10,
	}

	if proxyURL != "" {
		u, err := url.Parse(proxyURL)
		if err != nil {
			return nil, fmt.Errorf("parse PROXY_URL: %w", err)
		}
		if u.Scheme == "" || u.Host == "" {
			return nil, fmt.Errorf("PROXY_URL некорректен: нужен вид socks5://host:port или http://host:port")
		}
		transport.Proxy = http.ProxyURL(u)
	}

	var c *NetworkCounters
	if len(counters) > 0 {
		c = counters[0]
	}

	return &http.Client{
		Transport: NewConnMonitor(NewRetryTransport(transport, log, c), log, c),

		// Общий таймаут на запрос, включая тело ответа.
		Timeout: 300 * time.Second,
	}, nil
}
