package matterwiki

import "testing"

func TestFirmMember(t *testing.T) {
	for _, tc := range []struct {
		roles []string
		want  bool
	}{
		{[]string{"attorney"}, true},
		{[]string{"staff"}, true},
		{[]string{"admin"}, true},
		{[]string{"client"}, false},
		{[]string{"accountant"}, false},
		{nil, false},
	} {
		if got := firmMember(tc.roles); got != tc.want {
			t.Errorf("firmMember(%v) = %v, want %v", tc.roles, got, tc.want)
		}
	}
}
