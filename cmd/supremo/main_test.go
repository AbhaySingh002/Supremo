package main

import (
	"os"
	"testing"

	"github.com/AbhaySingh002/supremo/internal/agent"
)

func TestVersionDefaultsToNonEmptyValue(t *testing.T) {
	if version == "" {
		t.Fatal("version must be set for --version output")
	}
}

func TestDefaultCLIStartsFreshSessionAndResumeIsExplicit(t *testing.T) {
	options, err := parseCLI([]string{"--prompt", "hi"}, os.Stdin)
	if err != nil || options.session != "" || options.resume != "" {
		t.Fatalf("default options unexpectedly select a session: %#v, %v", options, err)
	}
	root := t.TempDir()
	first, err := openSession(root, options)
	if err != nil {
		t.Fatal(err)
	}
	second, err := openSession(root, options)
	if err != nil || first.ID == second.ID {
		t.Fatalf("default CLI session was reused: %q %q, %v", first.ID, second.ID, err)
	}
	if _, err := agent.LoadSession(root, first.ID); err != nil {
		t.Fatal(err)
	}
	resume, err := parseCLI([]string{"--resume", first.ID, "--prompt", "hi"}, os.Stdin)
	if err != nil || resume.resume != first.ID {
		t.Fatalf("resume parsing failed: %#v, %v", resume, err)
	}
	restored, err := openSession(root, resume)
	if err != nil || restored.ID != first.ID {
		t.Fatalf("explicit resume did not restore the requested session: %#v, %v", restored, err)
	}
}

func TestCLIRejectsCompetingSessionFlags(t *testing.T) {
	if _, err := parseCLI([]string{"--session", "one", "--resume", "two", "--prompt", "hi"}, os.Stdin); err == nil {
		t.Fatal("expected conflicting session flags to fail")
	}
}

func TestParseCLIUsesFlagsBeforeEnvironment(t *testing.T) {
	t.Setenv("SUPREMO_PROVIDER", "openai")
	t.Setenv("SUPREMO_MODEL", "env-model")
	options, err := parseCLI([]string{"--prompt", "hello", "--provider", "groq", "--model", "flag-model"}, os.Stdin)
	if err != nil || options.prompt != "hello" || options.overrides.Provider != "groq" || options.overrides.Model != "flag-model" {
		t.Fatalf("options=%#v err=%v", options, err)
	}
}

func TestParseCLIReadsPipedPrompt(t *testing.T) {
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := writer.WriteString("explain this project\n"); err != nil {
		t.Fatal(err)
	}
	_ = writer.Close()
	defer reader.Close()
	options, err := parseCLI(nil, reader)
	if err != nil || options.prompt != "explain this project" {
		t.Fatalf("options=%#v err=%v", options, err)
	}
}

func TestParseCLIServeIsExplicitAndDoesNotReadStdin(t *testing.T) {
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	_ = writer.Close()
	defer reader.Close()
	options, err := parseCLI([]string{"serve", "--listen", "127.0.0.1:9000"}, reader)
	if err != nil || !options.serve || options.listen != "127.0.0.1:9000" || options.prompt != "" {
		t.Fatalf("serve options=%#v err=%v", options, err)
	}
	if _, err := parseCLI([]string{"serve", "unexpected prompt"}, reader); err == nil {
		t.Fatal("serve must reject positional prompts")
	}
}

func TestParseCLIUpdateIsASubcommandNotAPrompt(t *testing.T) {
	for _, tc := range []struct {
		args  []string
		check bool
	}{
		{args: []string{"update"}},
		{args: []string{"update", "--check"}, check: true},
		{args: []string{"--update"}},
	} {
		options, err := parseCLI(tc.args, os.Stdin)
		if err != nil || !options.update || options.check != tc.check || options.prompt != "" {
			t.Fatalf("%v: options=%#v err=%v", tc.args, options, err)
		}
	}
	for _, args := range [][]string{{"update", "now"}, {"update", "--force"}, {"--update", "--prompt", "hi"}} {
		if _, err := parseCLI(args, os.Stdin); err == nil {
			t.Fatalf("%v: expected an error", args)
		}
	}
}

func TestResumeWithoutAnIDOpensThePicker(t *testing.T) {
	for _, args := range [][]string{{"--resume"}, {"-r"}, {"--resume", "--debug"}, {"--debug", "-r"}} {
		rest, pick := splitBareResume(args)
		if !pick || len(rest) != len(args)-1 {
			t.Errorf("%v: pick=%t rest=%v", args, pick, rest)
		}
	}
	if rest, pick := splitBareResume([]string{"--resume", "id", "--debug"}); pick || len(rest) != 3 {
		t.Errorf("explicit ID was taken for the picker: %v", rest)
	}
	for _, args := range [][]string{{"--continue", "--resume", "id"}, {"--session", "a", "-c"}, {"--resume", "--prompt", "hi"}} {
		if _, err := parseCLI(args, os.Stdin); err == nil {
			t.Errorf("%v should be rejected", args)
		}
	}
}

func TestContinueOpensTheLatestUsedChat(t *testing.T) {
	root := t.TempDir()
	if _, err := openSession(root, cliOptions{latest: true}); err == nil {
		t.Fatal("--continue without an earlier chat should fail")
	}
	used, err := agent.NewSession(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := used.Rename(root, "Used chat"); err != nil {
		t.Fatal(err)
	}
	if _, err := agent.NewSession(root); err != nil { // newer, but never prompted
		t.Fatal(err)
	}
	got, err := openSession(root, cliOptions{latest: true})
	if err != nil || got.ID != used.ID {
		t.Fatalf("--continue opened %#v, %v; want %s", got, err, used.ID)
	}
}
