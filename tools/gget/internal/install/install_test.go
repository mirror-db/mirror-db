package install

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/mirror-db/mirror-db/tools/gget/internal/asset"
	"github.com/mirror-db/mirror-db/tools/gget/internal/github"
	"github.com/mirror-db/mirror-db/tools/gget/internal/staging"
)

type fakeGitHub struct {
	selection   *github.Selection
	body        []byte
	published   bool
	resolveErr  error
	prepareErr  error
	downloadErr error
	calls       []string
}

func (f *fakeGitHub) Resolve(context.Context, string, string, asset.Target, asset.Options) (*github.Selection, error) {
	f.calls = append(f.calls, "resolve")
	if f.resolveErr != nil {
		return nil, f.resolveErr
	}
	return f.selection, nil
}

func (f *fakeGitHub) PrepareTransfer(context.Context, *github.Selection) (github.Transfer, error) {
	f.calls = append(f.calls, "prepare")
	if f.prepareErr != nil {
		return nil, f.prepareErr
	}
	return &fakeTransfer{client: f}, nil
}

type fakeTransfer struct {
	client *fakeGitHub
}

func (t *fakeTransfer) ChecksumPublished() bool { return t.client.published }

func (t *fakeTransfer) Download(_ context.Context, dst io.Writer) error {
	t.client.calls = append(t.client.calls, "download")
	if t.client.downloadErr != nil {
		return t.client.downloadErr
	}
	_, err := dst.Write(t.client.body)
	return err
}

type fakeStage struct {
	bytes.Buffer
	memory     bool
	paths      []string
	installErr error
	closeErr   error
	calls      []string
}

func (f *fakeStage) Write(p []byte) (int, error) {
	f.calls = append(f.calls, "write")
	return f.Buffer.Write(p)
}

func (f *fakeStage) Install(context.Context) ([]string, error) {
	f.calls = append(f.calls, "install")
	if f.installErr != nil {
		return nil, f.installErr
	}
	return f.paths, nil
}

func (f *fakeStage) Close() error {
	f.calls = append(f.calls, "close")
	return f.closeErr
}

func (f *fakeStage) Memory() bool { return f.memory }

func testSelection(size int64) *github.Selection {
	return &github.Selection{
		Release: github.Release{TagName: "v1"},
		Asset:   github.Asset{Name: "tool", Size: size},
	}
}

func testConfig(stdout, stderr io.Writer) Config {
	return Config{
		Repo:       "owner/tool",
		Version:    "latest",
		Target:     asset.Target{Arch: "amd64", Libc: "gnu"},
		Asset:      asset.Options{PreferredName: "tool"},
		InstallDir: "/install",
		Stdout:     stdout,
		Stderr:     stderr,
	}
}

func TestRunSuccess(t *testing.T) {
	t.Parallel()
	body := []byte("binary")
	client := &fakeGitHub{selection: testSelection(int64(len(body))), published: true, body: body}
	stage := &fakeStage{memory: true, paths: []string{"/install/tool"}}
	var stageOptions staging.Options
	var stdout, stderr bytes.Buffer
	err := Run(context.Background(), testConfig(&stdout, &stderr), Dependencies{
		GitHub: client,
		NewStage: func(opts staging.Options) (Stage, error) {
			stageOptions = opts
			stage.calls = append(stage.calls, "new")
			return stage, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := strings.Join(client.calls, ","), "resolve,prepare,download"; got != want {
		t.Fatalf("GitHub calls = %q, want %q", got, want)
	}
	if got, want := strings.Join(stage.calls, ","), "new,write,install,close"; got != want {
		t.Fatalf("stage calls = %q, want %q", got, want)
	}
	if stageOptions.AssetName != "tool" || stageOptions.ToolName != "tool" || stageOptions.InstallDir != "/install" || stageOptions.DeclaredSize != int64(len(body)) {
		t.Fatalf("stage options = %#v", stageOptions)
	}
	if stdout.String() != "/install/tool\n" {
		t.Fatalf("stdout = %q", stdout.String())
	}
	if stderr.String() != "gget: using memory staging\n" {
		t.Fatalf("stderr = %q", stderr.String())
	}
	if stage.String() != string(body) {
		t.Fatalf("staged body = %q", stage.String())
	}
}

func TestRunWithoutChecksumWarns(t *testing.T) {
	t.Parallel()
	body := []byte("binary")
	client := &fakeGitHub{selection: testSelection(int64(len(body))), body: body}
	stage := &fakeStage{}
	var stderr bytes.Buffer
	if err := Run(context.Background(), testConfig(io.Discard, &stderr), Dependencies{
		GitHub:   client,
		NewStage: func(staging.Options) (Stage, error) { return stage, nil },
	}); err != nil {
		t.Fatal(err)
	}
	if stderr.String() != "gget: warning: no checksum is published for tool\n" {
		t.Fatalf("stderr = %q", stderr.String())
	}
}

func TestRunFailuresStopTheSequence(t *testing.T) {
	t.Parallel()
	body := []byte("binary")
	sentinel := errors.New("sentinel")
	tests := []struct {
		name        string
		client      *fakeGitHub
		stage       *fakeStage
		newStageErr error
		stdout      io.Writer
		stderr      io.Writer
		wantError   string
		wantGitHub  string
		wantStage   string
	}{
		{
			name:       "resolve failure never creates staging",
			client:     &fakeGitHub{resolveErr: sentinel},
			wantError:  "sentinel",
			wantGitHub: "resolve",
		},
		{
			name:       "prepare failure never creates staging",
			client:     &fakeGitHub{selection: testSelection(int64(len(body))), prepareErr: errors.New("resolve checksum for tool: sentinel")},
			wantError:  "resolve checksum for tool",
			wantGitHub: "resolve,prepare",
		},
		{
			name:        "stage construction failure",
			client:      &fakeGitHub{selection: testSelection(int64(len(body))), published: true},
			newStageErr: sentinel,
			wantError:   "create installation staging",
			wantGitHub:  "resolve,prepare",
		},
		{
			name:       "download failure closes without install",
			client:     &fakeGitHub{selection: testSelection(int64(len(body))), published: true, downloadErr: sentinel},
			stage:      &fakeStage{},
			wantError:  "sentinel",
			wantGitHub: "resolve,prepare,download",
			wantStage:  "close",
		},
		{
			name:       "warning output failure prevents staging",
			client:     &fakeGitHub{selection: testSelection(int64(len(body)))},
			stderr:     errorWriter{err: sentinel},
			wantError:  "sentinel",
			wantGitHub: "resolve,prepare",
		},
		{
			name:       "memory output failure prevents download",
			client:     &fakeGitHub{selection: testSelection(int64(len(body))), published: true},
			stage:      &fakeStage{memory: true},
			stderr:     errorWriter{err: sentinel},
			wantError:  "sentinel",
			wantGitHub: "resolve,prepare",
			wantStage:  "close",
		},
		{
			name:       "install error",
			client:     &fakeGitHub{selection: testSelection(int64(len(body))), published: true, body: body},
			stage:      &fakeStage{installErr: sentinel},
			wantError:  "install tool",
			wantGitHub: "resolve,prepare,download",
			wantStage:  "write,install,close",
		},
		{
			name:       "close error",
			client:     &fakeGitHub{selection: testSelection(int64(len(body))), published: true, body: body},
			stage:      &fakeStage{closeErr: sentinel},
			wantError:  "clean installation staging",
			wantGitHub: "resolve,prepare,download",
			wantStage:  "write,install,close",
		},
		{
			name:       "stdout error still closes",
			client:     &fakeGitHub{selection: testSelection(int64(len(body))), published: true, body: body},
			stage:      &fakeStage{paths: []string{"/install/tool"}},
			stdout:     errorWriter{err: sentinel},
			wantError:  "sentinel",
			wantGitHub: "resolve,prepare,download",
			wantStage:  "write,install,close",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			stage := tt.stage
			if stage == nil {
				stage = &fakeStage{}
			}
			stdout, stderr := tt.stdout, tt.stderr
			if stdout == nil {
				stdout = io.Discard
			}
			if stderr == nil {
				stderr = io.Discard
			}
			err := Run(context.Background(), testConfig(stdout, stderr), Dependencies{
				GitHub: tt.client,
				NewStage: func(staging.Options) (Stage, error) {
					if tt.newStageErr != nil {
						return nil, tt.newStageErr
					}
					return stage, nil
				},
			})
			if err == nil || !strings.Contains(err.Error(), tt.wantError) {
				t.Fatalf("Run() error = %v, want substring %q", err, tt.wantError)
			}
			if got := strings.Join(tt.client.calls, ","); got != tt.wantGitHub {
				t.Fatalf("GitHub calls = %q, want %q", got, tt.wantGitHub)
			}
			if got := strings.Join(stage.calls, ","); got != tt.wantStage {
				t.Fatalf("stage calls = %q, want %q", got, tt.wantStage)
			}
		})
	}
}

func TestRunDoesNotReplacePrimaryErrorWithCloseError(t *testing.T) {
	t.Parallel()
	primary := errors.New("download failed")
	client := &fakeGitHub{
		selection:   testSelection(1),
		downloadErr: primary,
	}
	stage := &fakeStage{closeErr: errors.New("close failed")}
	err := Run(context.Background(), testConfig(io.Discard, io.Discard), Dependencies{
		GitHub:   client,
		NewStage: func(staging.Options) (Stage, error) { return stage, nil },
	})
	if !errors.Is(err, primary) {
		t.Fatalf("Run() error = %v, want primary error", err)
	}
	if strings.Contains(err.Error(), "close failed") {
		t.Fatalf("close error replaced primary error: %v", err)
	}
}

func TestRunRequiresDependencies(t *testing.T) {
	t.Parallel()
	if err := Run(context.Background(), Config{}, Dependencies{}); err == nil {
		t.Fatal("expected a dependency error")
	}
}

type errorWriter struct {
	err error
}

func (w errorWriter) Write([]byte) (int, error) { return 0, w.err }
