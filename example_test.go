package proxy_test

import (
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"

	"git.overspace/proxy"
)

func ExampleNew() {
	handler, err := proxy.New(&proxy.Config{}, log.New(io.Discard, "", 0))
	if err != nil {
		panic(err)
	}
	defer handler.Close()
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "http://localhost/", nil))
	fmt.Println(response.Code)

	// Output: 403
}
