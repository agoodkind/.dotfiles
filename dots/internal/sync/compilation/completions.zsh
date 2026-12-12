#!/usr/bin/env zsh
set -e
set -u

fpath=("$1" $fpath)
autoload -Uz compinit
dump_file="$2"
compinit -i -d "$dump_file"
if [[ ! -s "$dump_file.zwc" || "$dump_file" -nt "$dump_file.zwc" ]] || ! zcompile -t "$dump_file.zwc"; then
    zcompile "$dump_file"
fi
