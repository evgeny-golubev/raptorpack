package cli

import (
	"net/http"
	"os"
	"os/exec"
	"testing"

	"github.com/evgeny-golubev/raptorpack/internal/testenv"
)

func TestMain(m *testing.M) {
	if os.Getenv("TALK_TEST_AGENT") != "" { // started by newTalkAgent, with its test's variables
		os.Exit(m.Run())
	}
	testenv.Main(m)
}

// `update` in a test can't ask the real GitHub, nor start Homebrew.
func TestNothingOfTheUsersIsInReach(t *testing.T) {
	request, err := http.NewRequest(http.MethodGet, "https://github.com/evgeny-golubev/raptorpack/releases", nil)
	if err != nil {
		t.Fatal(err)
	}
	if proxy, err := http.ProxyFromEnvironment(request); err != nil || proxy == nil || proxy.Host != "127.0.0.1:1" {
		t.Errorf("GitHub is asked through %v, %v", proxy, err)
	}
	if path, err := exec.LookPath("sh"); err == nil {
		t.Errorf("the PATH has %s", path)
	}
}
