package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/kumoSleeping/iridium/internal/agents"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/passthrough"
)

func init() {
	localTools["_file"] = func(args []string) int {
		if err := runFile(args, os.Stdin, os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return exitError
		}
		return exitDone
	}
}

func runFile(args []string, in io.Reader, out io.Writer) error {
	if len(args) == 1 && args[0] == "mcp" {
		return passthrough.Serve(in, out, fileCommand)
	}
	if len(args) != 0 {
		return errors.New("expected ir _file [mcp]")
	}
	var req passthrough.Request
	if err := json.NewDecoder(io.LimitReader(in, 8<<20)).Decode(&req); err != nil {
		return err
	}
	result, err := fileCommand(req)
	if err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(result)
}

func fileCommand(req passthrough.Request) (passthrough.Result, error) {
	return (passthrough.Engine{Session: caller(), Exchange: exchangeFile}).Run(req)
}

// Keep shadows where the tool runs. Only content and its expected digest
// travel over the session's socket or the session-authenticated HTTP connection.
func exchangeFile(in passthrough.FileRequest) (out passthrough.FileReply, err error) {
	const route = "/v1/internal/files/tool"
	url, tok := agents.ForwardEnv(os.Getenv)
	if url == "" {
		e := newEnv(io.Discard, io.Discard)
		e.hc.Timeout = time.Minute
		err = e.do(http.MethodPost, route, in, &out)
		return
	}
	data, err := json.Marshal(in)
	if err != nil {
		return out, err
	}
	req, err := http.NewRequest(http.MethodPost, strings.TrimRight(url, "/")+route, bytes.NewReader(data))
	if err != nil {
		return out, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+tok)
	client := &http.Client{Timeout: time.Minute}
	resp, err := client.Do(req)
	if err != nil {
		return out, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		var ae api.Error
		if json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&ae) == nil && ae.Text() != "" {
			return out, errors.New(ae.Text())
		}
		return out, errors.New(resp.Status)
	}
	err = json.NewDecoder(io.LimitReader(resp.Body, 6<<20)).Decode(&out)
	return
}
