// adstool: Go port of the C++ AdsTool CLI.
package main

// log.go — port of the AdsLib Logger (Log.cpp / Log.h).

import (
	"fmt"
	"os"
	"time"
)

// logLevel mirrors Logger::logLevel: a message prints when its own
// level is >= logLevel; 4 disables all messages. Default: 1 (info).
var logLevel = 1

// logMsg ports Logger::Log: timestamp, category, message, newline.
// The C++ uses endl, so messages already ending in '\n' gain a blank
// line; messages without one get a single trailing newline.
func logMsg(level int, category, msg string) {
	if level >= logLevel {
		stamp := time.Now().Format("2006-01-02T15:04:05-0700 ")
		fmt.Fprint(os.Stderr, stamp+category+msg+"\n")
	}
}

func logVerbose(msg string) { logMsg(0, "Verbose: ", msg) }
func logInfo(msg string)    { logMsg(1, "Info: ", msg) }
func logWarn(msg string)    { logMsg(2, "Warning: ", msg) }
func logError(msg string)   { logMsg(3, "Error: ", msg) }
