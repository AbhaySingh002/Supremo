package agent

import "testing"

func TestStepCheckIsRareAndOnlyForLongRequests(t *testing.T) {
	var asked []int
	for step := range 26 {
		if stepCheck(step) != "" {
			asked = append(asked, step)
		}
	}
	if len(asked) != 4 || asked[0] != 10 || asked[3] != 25 {
		t.Fatalf("asked at steps %v", asked)
	}
}
