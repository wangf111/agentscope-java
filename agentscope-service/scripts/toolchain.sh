#!/usr/bin/env bash
# Prepare and verify read-only language toolchains on the work disk.
# Standard layout: /workspace/agentscope-toolchains/{python,jdk,maven,go,node}
# Does not write to the system disk and does not download from the network.
set -euo pipefail

ROOT="${AGENTSCOPE_TOOLCHAINS_ROOT:-/workspace/agentscope-toolchains}"
LANGS=(python jdk maven go node)

usage() {
  cat <<'EOF'
Usage:
  toolchain.sh prepare [python|jdk|maven|go|node ...]
  toolchain.sh verify  [python|jdk|maven|go|node ...]
  toolchain.sh dirs    [python|jdk|maven|go|node ...]

prepare copies already-installed local toolchains into the standard layout.
Sources can be overridden with PYTHON_SRC, JDK_SRC, MAVEN_SRC, GO_SRC, NODE_SRC, NPM_SRC.
EOF
}

on_workspace() {
  local path="$1"
  case "$path" in
    /workspace|/workspace/*) return 0 ;;
    *)
      echo "Refusing path outside /workspace: $path" >&2
      return 1
      ;;
  esac
}

src_for() {
  case "$1" in
    python) echo "${PYTHON_SRC:-/workspace/agentscope-toolchains/python}" ;;
    jdk) echo "${JDK_SRC:-/home/box/.local/opt/jdk-21.0.13.1+2}" ;;
    maven) echo "${MAVEN_SRC:-/home/box/.local/opt/apache-maven-3.9.9}" ;;
    go) echo "${GO_SRC:-/usr/local/go}" ;;
    node) echo "${NODE_SRC:-/usr/local/lib/nodejs/node}" ;;
  esac
}

copy_tree() {
  local src="$1" dest="$2"
  if [ ! -e "$src" ]; then
    echo "Missing source: $src" >&2
    return 1
  fi
  mkdir -p "$dest"
  if [ "$(readlink -f "$src")" = "$(readlink -f "$dest")" ]; then
    return 0
  fi
  cp -a "$src"/. "$dest"/
}

prepare_node() {
  local dest="$ROOT/node"
  local node_bin
  node_bin="$(src_for node)"
  local npm_src="${NPM_SRC:-/usr/local/lib/node_modules/npm}"
  mkdir -p "$dest/bin" "$dest/lib/node_modules"
  cp -a "$node_bin" "$dest/bin/node"
  chmod a+rx "$dest/bin/node"
  if [ ! -d "$npm_src" ]; then
    echo "Missing npm source: $npm_src" >&2
    return 1
  fi
  rm -rf "$dest/lib/node_modules/npm"
  cp -a "$npm_src" "$dest/lib/node_modules/npm"
  ln -sfn ../lib/node_modules/npm/bin/npm-cli.js "$dest/bin/npm"
  ln -sfn ../lib/node_modules/npm/bin/npx-cli.js "$dest/bin/npx"
}

prepare_one() {
  local lang="$1"
  local dest="$ROOT/$lang"
  case "$lang" in
    node) prepare_node ;;
    python|jdk|maven|go) copy_tree "$(src_for "$lang")" "$dest" ;;
    *) echo "Unknown language: $lang" >&2; return 1 ;;
  esac
  chmod -R a+rX "$dest"
  echo "prepared $lang -> $dest"
}

check_links() {
  local dir="$1"
  local bad=0
  while IFS= read -r -d '' link; do
    local target
    target="$(readlink "$link")"
    case "$target" in
      /*)
        echo "Absolute symlink: $link -> $target" >&2
        bad=1
        ;;
    esac
  done < <(find "$dir" -type l -print0)
  return "$bad"
}

verify_one() {
  local lang="$1"
  local dest="$ROOT/$lang"
  if [ ! -d "$dest" ]; then
    echo "MISSING $lang: $dest"
    return 1
  fi
  check_links "$dest" || return 1
  case "$lang" in
    python)
      "$dest/bin/python3" -B --version
      ;;
    jdk)
      "$dest/bin/java" -version
      "$dest/bin/javac" -version
      ;;
    maven)
      test -x "$dest/bin/mvn"
      echo "maven launcher ok: $dest/bin/mvn"
      ;;
    go)
      "$dest/bin/go" version
      ;;
    node)
      "$dest/bin/node" --version
      "$dest/bin/npm" --version
      ;;
  esac
  echo "verified $lang"
}

selected=("$@")
cmd="${1:-}"
if [ -z "$cmd" ]; then
  usage
  exit 1
fi
shift || true
if [ "$#" -eq 0 ]; then
  set -- "${LANGS[@]}"
fi

on_workspace "$ROOT"
mkdir -p "$ROOT"

case "$cmd" in
  prepare)
    for lang in "$@"; do prepare_one "$lang"; done
    ;;
  verify)
    status=0
    for lang in "$@"; do verify_one "$lang" || status=1; done
    exit "$status"
    ;;
  dirs)
    out=""
    for lang in "$@"; do
      if [ -d "$ROOT/$lang/bin" ]; then
        if [ -n "$out" ]; then out="$out:"; fi
        out="$out/opt/toolchains/$lang/bin"
      fi
    done
    echo "$out"
    ;;
  -h|--help|help) usage ;;
  *) usage; exit 1 ;;
esac
