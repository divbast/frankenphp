#!/usr/bin/env bash
# SPDX-License-Identifier: BSD-2-Clause
# SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

# Fails the build unless spc fetched libaom at the AOM release tag the
# craft.yml it was given names, whenever the build has libaom at all.
# SPC_CACHE names spc's download cache and CRAFT that craft.yml, as
# build-static.sh rendered it.
#
# libaom's own spc config clones its main branch's head. The builder's
# craft.yml names libaom under custom-git at a release tag, or
# cmd/frankenphp-libaom adds such an entry at LIBAOM_TAG, its floor, and spc
# ignores the entry, without a word, when the name in it is not one it
# downloads. Its cache records a git clone's version as
# "dev-<ref>+<short commit>", so only a clone of the tag reads
# "dev-<tag>+". An app without gd, such as Baikal, has no libaom, and
# passes, unless the cache lists libavif or a source from aomedia's
# repository without it, which fails: spc would have ignored the
# custom-git entry for a renamed package. It passes only on a cache the
# craft wrote: the Containerfile's go-xcaddy step writes one first, holding
# go-xcaddy alone, and no libaom in that proves nothing. Every craft fetches
# php-src; install-pkg never does.
set -euo pipefail

CACHE="${SPC_CACHE:-dist/downloads/.cache.json}"
CRAFT_YML="${CRAFT:-dist/craft.yml}"
FAILED=0

fail() {
	echo "ERROR: ${1}" >&2
	FAILED=1
}

if [[ ! -s "${CRAFT_YML}" ]]; then
	fail "CRAFT names no craft.yml: ${CRAFT_YML}"
fi
if [[ ! -s "${CACHE}" ]]; then
	fail "SPC_CACHE names no download cache: ${CACHE}"
fi
if ((FAILED)); then
	exit 1
fi

# The ref in each libaom:<ref>:<url> entry, with every comment cut off
# first: a whole-line one, and a trailing one, which YAML starts with a #
# after a space. frankenphp-libaom left exactly one.
refs=$(sed -E 's/(^|[[:space:]])#.*$//' "${CRAFT_YML}" | grep -oE "[\"'[:space:],[]libaom:[^:\"']+:" | cut -d: -f2 || true)
count=$(grep -c . <<<"${refs}" || true)
if ((count != 1)); then
	fail "${CRAFT_YML} names libaom ${count} times under custom-git, want once: frankenphp-libaom did not run on it, or it is not the craft.yml spc read."
	exit 1
fi
TAG="${refs}"

# spc's cache is one JSON object, keyed by each artifact it fetched. jq
# says above the ERROR line what it could not read.
if ! names=$(jq -r 'if type == "object" then keys[] else error("not one JSON object") end' "${CACHE}"); then
	fail "${CACHE} is not spc's download cache, or jq cannot read it."
	exit 1
fi
if ! grep -qxF php-src <<<"${names}"; then
	fail "${CACHE} has no php-src, which every spc craft fetches: the craft did not write this cache, so it shows nothing about libaom."
	exit 1
fi
if ! grep -qxF libaom <<<"${names}"; then
	# No libaom is a pass only for a build that has nothing to bring it in.
	# libavif needs the codec, and aomedia's repository is where libaom comes
	# from: either in the cache without a libaom entry means spc fetched the
	# codec under another name, or the custom-git entry missed, and the pin
	# proves nothing.
	reason=""
	if grep -qxF libavif <<<"${names}"; then
		reason="libavif, which needs libaom,"
	elif jq -e 'any(.[]; (.source.config.url? // "") | type == "string" and contains("aomedia.googlesource.com"))' "${CACHE}" >/dev/null; then
		reason="a source from aomedia.googlesource.com, where libaom comes from,"
	fi
	if [[ -n "${reason}" ]]; then
		fail "${CACHE} lists ${reason} but has no libaom entry: spc renamed its libaom package, or fetched it another way, so it ignored the custom-git entry and the libaom entry in ${CRAFT_YML} pins nothing."
		exit 1
	fi
	echo "no libaom in this build, so the libaom entry in ${CRAFT_YML} pins nothing here"
	exit 0
fi

# jq says above the ERROR line what it could not read.
if ! version=$(jq -r '.libaom.source.version // empty' "${CACHE}"); then
	fail "spc's entry for libaom in ${CACHE} is not the shape spc writes, an object with a source."
	exit 1
fi
if [[ -z "${version}" ]]; then
	fail "spc recorded no version for libaom's source in ${CACHE}."
elif [[ "${version}" != "dev-${TAG}+"* ]]; then
	fail "spc fetched libaom ${version}, but ${CRAFT_YML} names libaom at ${TAG}: spc ignored the custom-git entry there."
fi

if ((FAILED)); then
	exit 1
fi
echo "libaom is ${version}, the AOM release ${CRAFT_YML} names"
