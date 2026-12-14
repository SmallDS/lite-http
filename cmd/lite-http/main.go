package main

import (
	"fmt"
	"litehttp/internal/app"
	"os"
)

func main() {
	var e error
	switch {
	case len(os.Args) == 1:
		e = app.Run()
	case len(os.Args) == 2 && os.Args[1] == "setup-token":
		e = app.Recover()
	default:
		fmt.Fprintln(os.Stderr, "用法: lite-http [setup-token]")
		os.Exit(2)
	}
	if e != nil {
		fmt.Fprintln(os.Stderr, "Lite HTTP 启动或控制失败", e)
		os.Exit(1)
	}
}
