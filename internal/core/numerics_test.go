package core

import (
	"reflect"
	"testing"
)

func TestDropEchoedCounts(t *testing.T) {
	for _, c := range []struct{ in, want []string }{
		{[]string{"53", "134", "Current local users 53, max 134"}, []string{"Current local users 53, max 134"}},
		{[]string{"Current local users: 53  Max: 134"}, []string{"Current local users: 53  Max: 134"}},
		{[]string{"9", "operator(s) online"}, []string{"9", "operator(s) online"}},
		{[]string{"#chan", "5", "topic 5"}, []string{"#chan", "5", "topic 5"}},
		{[]string{"5", "1", "Current 51"}, []string{"5", "1", "Current 51"}},
	} {
		if got := dropEchoedCounts(c.in); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%q: got %q", c.in, got)
		}
	}
}
