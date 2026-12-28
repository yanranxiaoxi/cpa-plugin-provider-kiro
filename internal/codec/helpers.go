package kiro

import (
	"crypto/rand"
	"fmt"
	api "github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

type Credential struct{ ProfileArn string }
type executorRPC = api.ExecutorRequest

func newUUID() string {
	var b [16]byte
	rand.Read(b[:])
	b[6] = b[6]&15 | 64
	b[8] = b[8]&63 | 128
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}
func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}
func catalogEfforts(fields map[string]any, id string) []string {
	levels, _ := fields[id].([]string)
	return levels
}
