// Package testutil содержит общие помощники для тестов, которые должны
// работать одинаково на Windows, macOS и Linux.
package testutil

import "runtime"

// ExeSuffix возвращает суффикс исполняемого файла текущей платформы:
// ".exe" на Windows и пустую строку на остальных.
func ExeSuffix() string {
	if runtime.GOOS == "windows" {
		return ".exe"
	}
	return ""
}
