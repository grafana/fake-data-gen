package netdefault

import (
	"errors"
	"strings"
	"testing"
)

const header = "Iface\tDestination\tGateway \tFlags\tRefCnt\tUse\tMetric\tMask\t\tMTU\tWindow\tIRTT\n"

func TestParseRoutes(t *testing.T) {
	tests := []struct {
		name    string
		in      string
		want    string
		wantErr error
	}{
		{
			name: "docker bridge",
			in: header +
				"eth0\t00000000\t010011AC\t0003\t0\t0\t0\t00000000\t0\t0\t0\n" +
				"eth0\t000011AC\t00000000\t0001\t0\t0\t0\tFFFF0000\t0\t0\t0\n",
			want: "172.17.0.1",
		},
		{
			name: "default not first",
			in: header +
				"eth0\t0000FEA9\t00000000\t0001\t0\t0\t1000\t0000FFFF\t0\t0\t0\n" +
				"eth0\t00000000\t0101A8C0\t0003\t0\t0\t100\t00000000\t0\t0\t0\n",
			want: "192.168.1.1",
		},
		{
			name:    "no default route",
			in:      header + "eth0\t000011AC\t00000000\t0001\t0\t0\t0\tFFFF0000\t0\t0\t0\n",
			wantErr: ErrNoDefaultRoute,
		},
		{name: "header only", in: header, wantErr: ErrNoDefaultRoute},
		{name: "empty", in: "", wantErr: ErrNoDefaultRoute},
		{
			name: "default with zero gateway is skipped",
			in: header +
				"tun0\t00000000\t00000000\t0001\t0\t0\t0\t00000000\t0\t0\t0\n" +
				"eth0\t00000000\t010011AC\t0003\t0\t0\t0\t00000000\t0\t0\t0\n",
			want: "172.17.0.1",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseRoutes(strings.NewReader(tt.in))
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
			if got != tt.want {
				t.Fatalf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestParseRoutesBadHex(t *testing.T) {
	if _, err := ParseRoutes(strings.NewReader(header + "eth0\t00000000\tZZZZ\t0003\n")); err == nil {
		t.Fatal("expected error for malformed gateway")
	}
}
