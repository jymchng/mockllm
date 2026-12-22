package main

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/mockllm/mockllm/internal/client"
)

func clientNew(addr string) *client.Client { return client.New(addr) }

// printResult renders a JSON map as human-readable output, or raw JSON when
// the --json flag is set.
func printResult(v any, asJSON bool) {
	if asJSON {
		b, _ := json.MarshalIndent(v, "", "  ")
		fmt.Println(string(b))
		return
	}
	printValue(v, 0)
}

func printValue(v any, indent int) {
	switch t := v.(type) {
	case map[string]any:
		keys := make([]string, 0, len(t))
		for k := range t {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		pad := strings.Repeat("  ", indent)
		for _, k := range keys {
			val := t[k]
			if m, ok := val.(map[string]any); ok {
				fmt.Printf("%s%s:\n", pad, k)
				printValue(m, indent+1)
				continue
			}
			if arr, ok := val.([]any); ok {
				fmt.Printf("%s%s: (%d items)\n", pad, k, len(arr))
				for _, item := range arr {
					printValue(item, indent+1)
				}
				continue
			}
			fmt.Printf("%s%s: %v\n", pad, k, val)
		}
	case []any:
		for _, item := range t {
			printValue(item, indent)
			fmt.Println()
		}
	default:
		fmt.Printf("%v\n", v)
	}
}

func mustFile(path string, data []byte) error {
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return err
	}
	fmt.Printf("wrote %s\n", path)
	return nil
}
