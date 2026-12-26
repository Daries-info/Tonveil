package backup

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/Daries-info/Tonveil/pkg/utils"
)

// toolStall ends a database tool that makes no progress.
const toolStall = 10 * time.Minute

type tail struct{ bytes.Buffer }

func (t *tail) Write(p []byte) (int, error) {
	n := len(p)
	t.Buffer.Write(p)
	if over := t.Len() - 4096; over > 0 {
		t.Next(over)
	}
	return n, nil
}

type watched struct {
	w     io.Writer
	r     io.Reader
	stall *time.Timer
}

func (w watched) Write(p []byte) (int, error) {
	w.stall.Reset(toolStall)
	return w.w.Write(p)
}

func (w watched) Read(p []byte) (int, error) {
	w.stall.Reset(toolStall)
	return w.r.Read(p)
}

// runTool runs pg_dump or pg_restore. The password goes into the environment,
// never into the arguments.
func runTool(ctx context.Context, db utils.Config, name string, in io.Reader, out io.Writer, args ...string) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stall := time.AfterFunc(toolStall, cancel)
	defer stall.Stop()
	connection := []string{
		"--no-password", "--host=127.0.0.1", "--port=" + strconv.Itoa(db.DBPort), "--username=" + db.DBUser,
		"--dbname=" + db.DBName,
	}
	cmd := exec.CommandContext(ctx, name, append(connection, args...)...)
	// A killed tool must not be waited for while its output hangs.
	cmd.WaitDelay = 10 * time.Second
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "PGPASSWORD=" + db.DBPassword, "LC_ALL=C"}
	var errs tail
	cmd.Stderr = &errs
	if in != nil {
		cmd.Stdin = watched{r: in, stall: stall}
	}
	if out != nil {
		cmd.Stdout = watched{w: out, stall: stall}
	}
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return errors.Join(ctx.Err(), err)
		}
		return fmt.Errorf("%s: %w: %s", name, err, strings.TrimSpace(errs.String()))
	}
	return nil
}
