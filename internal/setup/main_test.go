package setup

import (
	"testing"

	"github.com/evgeny-golubev/raptorpack/internal/testenv"
)

func TestMain(m *testing.M) {
	releases = "http://127.0.0.1:1" // nothing listens there
	testenv.Main(m)
}
