#!/usr/bin/env bash
# SPDX-License-Identifier: BSD-2-Clause
# SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

# Runs the builder's build-static.sh, up to three times in all, waiting 10 s
# and then 30 s between runs, and retries only when the failed run's
# spc.shell.log shows a Go module fetch that the network failed: Go's own
# `reading https://<url>: <error>` or a `dial tcp` error. xcaddy writes a
# new go.mod on every build, so every build checks module sums against
# sum.golang.org live, whose server resets connections now and then, and go
# does not retry. Any other failure ends the run at once. A failed run that
# will not be retried prints the end of each log there is, as the build step
# always did, and exits with build-static.sh's own code.
#
# A second run is safe: build-static.sh renders dist/craft.yml afresh from
# the builder's craft.yml, and spc reuses its download cache and buildroot.
#
# BUILD_STATIC names the script (default /go/src/app/build-static.sh),
# LOG_DIR spc's logs (default /go/src/app/dist/log), and RETRY_DELAYS the
# waits in seconds, 10 30 unless a test says otherwise; the number of waits
# plus one is the number of runs.
set -uo pipefail

BUILD="${BUILD_STATIC:-/go/src/app/build-static.sh}"
LOGS="${LOG_DIR:-/go/src/app/dist/log}"
read -r -a DELAYS <<<"${RETRY_DELAYS:-10 30}"
SHELL_LOG="${LOGS}/spc.shell.log"
OUTPUT_LOG="${LOGS}/spc.output.log"

# Go's fetch error names the URL it read, and the dial error names the
# connection it could not make; nothing broader counts.
NETWORK='reading https://[^[:space:]]+: |dial tcp'

# fresh prints what this run added to the log, given a copy of the log as
# it was before the run. A log spc rewrote, not appended to, is printed
# whole. Nothing is printed for a missing log.
fresh() {
	local before="${1}" size
	[[ -f "${SHELL_LOG}" ]] || return 0
	size="$(wc -c <"${before}")"
	if cmp -s -n "${size}" "${before}" "${SHELL_LOG}"; then
		tail -c "+$((size + 1))" "${SHELL_LOG}"
	else
		cat "${SHELL_LOG}"
	fi
}

# network prints the last network error this run added to the log, and
# fails when there is none.
network() {
	local found
	found="$(fresh "${1}" | grep -E -- "${NETWORK}" | tail -n 1)"
	[[ -n "${found}" ]] || return 1
	printf '%s\n' "${found}"
}

# tails prints the end of each log there is. A missing log is skipped
# rather than handed to tail, whose failure would replace the exit code.
tails() {
	local log
	for log in "${OUTPUT_LOG}" "${SHELL_LOG}"; do
		if [[ -f "${log}" ]]; then
			echo "build-static.sh failed; the last 400 lines of ${log}:" >&2
			tail -n 400 "${log}" >&2
		fi
	done
}

total=$((${#DELAYS[@]} + 1))
attempt=1
before="$(mktemp)"
trap 'rm -f "${before}"' EXIT
while :; do
	: >"${before}"
	if [[ -f "${SHELL_LOG}" ]]; then
		cp "${SHELL_LOG}" "${before}"
	fi
	"${BUILD}" "$@"
	rc=$?
	if ((rc == 0)); then
		exit 0
	fi
	if ((attempt < total)) && match="$(network "${before}")"; then
		delay="${DELAYS[attempt - 1]}"
		echo "build-static.sh: attempt ${attempt} of ${total} failed on a network error, retrying in ${delay}s: ${match}" >&2
		sleep "${delay}"
		attempt=$((attempt + 1))
		continue
	fi
	tails
	if ((attempt > 1)); then
		echo "build-static.sh: attempt ${attempt} of ${total} failed, giving up" >&2
	fi
	exit "${rc}"
done
