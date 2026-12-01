package httpapi_test

import (
	"net/http/httptest"
	"testing"
)

func TestRemainderEstimateRouteRequiresAuthentication(t *testing.T) {
	_, _, server, _ := reviewSetup(t)
	rr := httptest.NewRecorder()
	server.Handler().ServeHTTP(rr, httptest.NewRequest("GET", "/api/v1/accounts/a/holdings/JP:7203/sell-remainder/estimate", nil))
	if rr.Code != 401 {
		t.Fatalf("estimate endpoint must reach auth middleware: expected401 got%d body=%s", rr.Code, rr.Body.String())
	}
}
