package main

import "testing"

func TestOpenMausBotModelGatewayURLUsesOnlyLocalPortalListener(t *testing.T) {
	tests := []struct {
		listen string
		want   string
		bad    bool
	}{
		{listen: ":8080", want: "http://127.0.0.1:8080/api/model/v1"},
		{listen: "0.0.0.0:8081", want: "http://127.0.0.1:8081/api/model/v1"},
		{listen: "[::]:8082", want: "http://[::1]:8082/api/model/v1"},
		{listen: "127.0.0.1:8083", want: "http://127.0.0.1:8083/api/model/v1"},
		{listen: "localhost:8084", want: "http://127.0.0.1:8084/api/model/v1"},
		{listen: "192.0.2.9:8080", bad: true},
		{listen: ":0", bad: true},
		{listen: "not-an-address", bad: true},
	}
	for _, test := range tests {
		got, err := openMausBotModelGatewayURL(test.listen)
		if test.bad {
			if err == nil {
				t.Errorf("openMausBotModelGatewayURL(%q) = %q, want error", test.listen, got)
			}
			continue
		}
		if err != nil || got != test.want {
			t.Errorf("openMausBotModelGatewayURL(%q) = %q, %v, want %q", test.listen, got, err, test.want)
		}
	}
}
