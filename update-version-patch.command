#!/bin/zsh -l

cd -- "${0:A:h}" || exit 1
node build/release/package.mjs bump-version patch
