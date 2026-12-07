// androidstub 是原生 CLI 替身，用于验证 Git Bash 到原生进程的 argv 边界。
package main

import (
	"encoding/json"
	"fmt"
	"os"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	file, err := os.OpenFile(os.Getenv("FAKE_ANDROID_LOG"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	call := struct {
		Cwd     string   `json:"cwd"`
		Args    []string `json:"args"`
		ArgConv string   `json:"argConv"`
	}{cwd, os.Args[1:], os.Getenv("MSYS2_ARG_CONV_EXCL")}
	writeErr := json.NewEncoder(file).Encode(call)
	closeErr := file.Close()
	if writeErr != nil {
		return writeErr
	}
	if closeErr != nil {
		return closeErr
	}
	fmt.Println("build-ok")
	return nil
}
