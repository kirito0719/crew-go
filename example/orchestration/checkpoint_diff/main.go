// checkpoint_diff 比较两份由 compose_v2.MarshalCheckpoint 导出的 JSON 存档。
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"

	"crew-go/compose_v2"
)

func readCheckpoint(path string) (*compose_v2.Checkpoint, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, errors.New("cannot open checkpoint")
	}
	defer f.Close()
	dec := json.NewDecoder(f)
	dec.DisallowUnknownFields()
	var cp *compose_v2.Checkpoint
	if err := dec.Decode(&cp); err != nil || cp == nil || dec.Decode(new(any)) != io.EOF {
		return nil, errors.New("expected one checkpoint JSON object with known fields")
	}
	return cp, nil
}

func run(args []string, out io.Writer) error {
	if len(args) != 2 {
		return errors.New("usage: checkpoint_diff BEFORE.json AFTER.json")
	}
	left, err := readCheckpoint(args[0])
	if err != nil {
		return fmt.Errorf("before: %w", err)
	}
	right, err := readCheckpoint(args[1])
	if err != nil {
		return fmt.Errorf("after: %w", err)
	}
	diff, err := compose_v2.DiffCheckpoints(left, right)
	if err != nil {
		return err
	}
	encoder := json.NewEncoder(out)
	encoder.SetIndent("", "  ")
	return encoder.Encode(diff)
}

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
