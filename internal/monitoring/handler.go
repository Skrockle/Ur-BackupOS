package monitoring

import (
	"errors"
	"net/http"
	"reflect"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// NewHandler constructs an internal handler. It does not open a listener or
// authenticate clients: the future server must enforce mTLS before routing here.
func NewHandler(source SnapshotSource) (http.Handler, error) {
	return newHandler(source, 5*time.Second)
}

func newHandler(source SnapshotSource, timeout time.Duration) (http.Handler, error) {
	if source == nil {
		return nil, errors.New("missing monitoring snapshot source")
	}
	v := reflect.ValueOf(source)
	switch v.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		if v.IsNil() {
			return nil, errors.New("missing monitoring snapshot source")
		}
	}
	registry := prometheus.NewRegistry()
	if err := registry.Register(newCollector(source)); err != nil {
		return nil, errors.New("monitoring registration failed")
	}
	metrics := promhttp.HandlerFor(registry, promhttp.HandlerOpts{
		MaxRequestsInFlight: 2,
		Timeout:             timeout,
		DisableCompression:  true,
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if r.URL.Path != "/metrics" {
			http.Error(w, "monitoring route not found", http.StatusNotFound)
			return
		}
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			http.Error(w, "monitoring method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if r.URL.RawQuery != "" || r.URL.ForceQuery {
			http.Error(w, "monitoring parameters not allowed", http.StatusBadRequest)
			return
		}
		metrics.ServeHTTP(w, r)
	}), nil
}
