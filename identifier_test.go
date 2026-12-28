package main

import (
	abi "github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	api "github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
	"testing"
)

func TestRegistrationName(t *testing.T) {
	s := newService(nil)
	defer s.Close()
	v, err := s.dispatch(abi.MethodPluginRegister, []byte("{}"))
	if err != nil {
		t.Fatal(err)
	}
	if v.(object)["metadata"].(api.Metadata).Name != "Kiro Provider" {
		t.Fatal("plugin name")
	}
}
