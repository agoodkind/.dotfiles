#!/usr/bin/env zsh

# Bulk updates remove the dump before running compinit with a different fpath.
typeset -gA ZINIT
ZINIT[ZCOMPDUMP_PATH]="${2:?Specify a temporary completion dump}"

if ! source "${1:?Specify the path to zinit.zsh}"; then
    print -u2 -- "Cannot load Zinit from $1"
    exit 1
fi

update_zinit_plugins() {
    local plugins_dir="${ZINIT[PLUGINS_DIR]:?Zinit must provide its plugin directory}"
    local source_file
    local -i result

    # Zinit updates its own checkout before updating plugins.
    zinit update --all --quiet
    result=$?
    if ((result != 0)); then
        print -u2 -- "Zinit could not update all plugins."
        return "$result"
    fi

    # Zinit normally compiles plugins in its update hooks.
    for source_file in "$plugins_dir"/*/*.{plugin.zsh,zsh-theme}(N.); do
        if [[ ! -s "$source_file.zwc" || "$source_file" -nt "$source_file.zwc" ]]; then
            zinit compile --all
            result=$?
            if ((result != 0)); then
                print -u2 -- "Zinit could not compile plugins."
                return "$result"
            fi
            break
        fi
    done

    print
    print -r -- "[zinit-plugins-dir: $plugins_dir]"
}

update_zinit_plugins
