#!/bin/zsh -f
cd -- "${0:A:h}" || exit 1
exec ./.venv/bin/python3 -B -u ./desktop.py second
