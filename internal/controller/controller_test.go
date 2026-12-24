package controller

import (
	"testing"

	googoleak "go.uber.org/goleak"
)

func TestMain(m *testing.M) {
	googoleak.VerifyTestMain(m)
}
