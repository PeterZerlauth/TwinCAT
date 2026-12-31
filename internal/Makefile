# ADS router developer tasks. Run "make" for the list.
#
# Background mode (start/stop) needs no Ctrl+C: stop sends
# SIGTERM, which the router traps for a clean shutdown.

## build    compile cmd/ads-router/ads-router
## run      run in the foreground (Ctrl+C stops it)
## start    run in the background; the terminal stays free
## stop     stop the background router (clean SIGTERM shutdown)
## restart  stop, then start
## status   is the background router running?
## logs     follow the background router log
## test     run the Go test suites (all modules)

ROUTER_DIR := ../cmd/ads-router
BIN        := ads-router
PID_FILE   := /tmp/ads-router.pid
LOG_FILE   := /tmp/ads-router.log
LOGFLAGS   ?=

.DEFAULT_GOAL := help
.PHONY: help build run start stop restart status logs test

help:
	@grep '^## ' Makefile | cut -c 4-

build:
	cd $(ROUTER_DIR) && go build -o $(BIN) .

run: build
	cd $(ROUTER_DIR) && exec ./$(BIN) $(LOGFLAGS)

start: build
	@if [ -f $(PID_FILE) ] && ps -p $$(cat $(PID_FILE)) -o args= 2>/dev/null | grep -q router; then \
		echo "router already running (pid $$(cat $(PID_FILE))) - use make restart"; \
		exit 1; \
	fi; \
	rm -f $(PID_FILE); \
	nohup sh -c 'cd $(ROUTER_DIR) && exec ./$(BIN) $(LOGFLAGS)' >$(LOG_FILE) 2>&1 & \
	echo $$! > $(PID_FILE); \
	sleep 1; \
	if ps -p $$(cat $(PID_FILE)) >/dev/null 2>&1; then \
		echo "router running (pid $$(cat $(PID_FILE)))"; \
		echo "make stop | make restart | make status | make logs"; \
	else \
		echo "router failed to start:"; \
		cat $(LOG_FILE); \
		rm -f $(PID_FILE); \
		exit 1; \
	fi

stop:
	@if [ ! -f $(PID_FILE) ]; then \
		echo "router is not running (no $(PID_FILE))"; \
		exit 0; \
	fi; \
	pid=$$(cat $(PID_FILE)); \
	if ! ps -p $$pid -o args= 2>/dev/null | grep -q router; then \
		echo "stale pid file ($$pid); cleaned up"; \
		rm -f $(PID_FILE); \
		exit 0; \
	fi; \
	kill $$pid; \
	i=0; \
	while ps -p $$pid >/dev/null 2>&1 && [ $$i -lt 50 ]; do \
		sleep 0.1; \
		i=$$((i + 1)); \
	done; \
	if ps -p $$pid >/dev/null 2>&1; then \
		kill -9 $$pid; \
		echo "router did not stop in 5s; killed"; \
	else \
		echo "router stopped"; \
	fi; \
	rm -f $(PID_FILE)

restart: stop start

status:
	@if [ -f $(PID_FILE) ] && ps -p $$(cat $(PID_FILE)) -o args= 2>/dev/null | grep -q router; then \
		echo "router running (pid $$(cat $(PID_FILE)))"; \
		tail -n 5 $(LOG_FILE) 2>/dev/null; \
	else \
		echo "router is not running"; \
	fi

logs:
	tail -n 50 -f $(LOG_FILE)

test:
	go test -race -count=1 ./...
	@for d in ../cmd/ads-client ../cmd/ads-router ../cmd/ads-server; do \
		echo "==> $$d"; \
		(cd $$d && go test -race -count=1 ./...) || exit 1; \
	done