package main

import "testing"

func TestCallWithoutTheCoreSaysSo(t *testing.T) {
	if ky_call(1, nil, nil) != -1 {
		t.Error("the caller waits for an answer that never comes")
	}
}
