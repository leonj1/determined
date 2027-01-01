package models

import "testing"

func TestSessionRecordURLForUsesRecordedBindHost(t *testing.T) {
	tests := []struct {
		name   string
		record SessionRecord
		want   string
	}{
		{name: "legacy record without host uses localhost", record: SessionRecord{PID: 1, Port: 8931}, want: "http://localhost:8931/"},
		{name: "specific IPv4 host is preserved", record: SessionRecord{PID: 1, Port: 8931, Host: "127.0.0.2"}, want: "http://127.0.0.2:8931/"},
		{name: "IPv4 wildcard uses localhost", record: SessionRecord{PID: 1, Port: 8931, Host: "0.0.0.0"}, want: "http://localhost:8931/"},
		{name: "IPv6 wildcard uses localhost", record: SessionRecord{PID: 1, Port: 8931, Host: "::"}, want: "http://localhost:8931/"},
		{name: "specific IPv6 host is bracketed", record: SessionRecord{PID: 1, Port: 8931, Host: "::1"}, want: "http://[::1]:8931/"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := test.record.URLFor(); got != test.want {
				t.Fatalf("URLFor() = %q, want %q", got, test.want)
			}
		})
	}
}
