#!/usr/bin/env python3
"""Auto-fix shell shorthand test expressions reported by ast-grep.

Rewrites shorthand test chains into explicit if/then/fi blocks:
  [[ cond ]] && action  ->  if [[ cond ]]; then / action / fi
  [[ cond ]] || action  ->  if [[ ! (cond) ]]; then / action / fi
  (( expr )) && action  ->  if (( expr )); then / action / fi
  (( expr )) || action  ->  if ! (( expr )); then / action / fi

Usage:
  linting/shell-autofix.py                # fix all repository shell files
  linting/shell-autofix.py file.sh ...    # fix specific files or directories
  linting/shell-autofix.py --dry-run      # preview fixes without editing files
"""

from __future__ import annotations

import json
import subprocess
import sys
from collections.abc import Sequence
from dataclasses import dataclass
from pathlib import Path
from typing import Literal, TypeAlias, cast

JsonScalar: TypeAlias = str | int | float | bool | None
JsonValue: TypeAlias = JsonScalar | list["JsonValue"] | dict[str, "JsonValue"]
ExpressionKind: TypeAlias = Literal["bracket", "arithmetic"]
LogicalOperator: TypeAlias = Literal["&&", "||"]

DEFAULT_PATHS: tuple[str, ...] = (
    "bash/",
    "zshrc/",
    "git-global-hooks/",
    "lib/motd/",
    "dots/",
    "linting/",
    "install.sh",
    "sync.sh",
    "uninstall.sh",
)

AST_GREP_COMMAND = "ast-grep"
AST_GREP_SCAN_SUBCOMMAND = "scan"
AST_GREP_JSON_FLAG = "--json"

DRY_RUN_FLAG = "--dry-run"
HELP_FLAGS: tuple[str, ...] = ("-h", "--help")
OPTION_PREFIX = "-"

BRACKET_OPEN = "[["
BRACKET_CLOSE = "]]"
ARITHMETIC_OPEN = "(("
ARITHMETIC_CLOSE = "))"
AND_OPERATOR: LogicalOperator = "&&"
OR_OPERATOR: LogicalOperator = "||"
TOKEN_WIDTH = 2

EXPRESSION_KIND_BRACKET: ExpressionKind = "bracket"
EXPRESSION_KIND_ARITHMETIC: ExpressionKind = "arithmetic"

INDENT_STEP = "    "
SPACE_CHARACTER = " "
NEWLINE = "\n"
EMPTY_STRING = ""

KEY_FILE = "file"
KEY_TEXT = "text"
KEY_RANGE = "range"
KEY_START = "start"
KEY_END = "end"
KEY_LINE = "line"
KEY_COLUMN = "column"

EXIT_SUCCESS = 0
EXIT_VIOLATIONS_FOUND = 1
EXIT_FAILURE = 1
EXIT_USAGE_ERROR = 2

SINGLE_FIX_COUNT = 1
LINE_NUMBER_OFFSET = 1
INITIAL_DEPTH = 0
STEP_ONE = 1

USAGE_TEXT = (
    "Usage: linting/shell-autofix.py [--dry-run] [path ...]\n"
    "Fix shell shorthand test expressions reported by ast-grep."
)


class AutofixError(RuntimeError):
    """Raise when scanning, parsing, or validating inputs fails."""


@dataclass(frozen=True)
class CliOptions:
    """Store parsed command-line options for the autofix runner."""

    dry_run: bool
    show_help: bool
    target_paths: tuple[str, ...]


@dataclass(frozen=True)
class SourcePosition:
    """Represent a zero-based line and column position from ast-grep."""

    line: int
    column: int


@dataclass(frozen=True)
class SourceRange:
    """Represent the inclusive line span for a single ast-grep match."""

    start: SourcePosition
    end: SourcePosition


@dataclass(frozen=True)
class Violation:
    """Represent one ast-grep violation entry."""

    file_path: str
    text: str
    source_range: SourceRange


@dataclass(frozen=True)
class ShorthandExpression:
    """Represent a parsed shell shorthand test expression."""

    kind: ExpressionKind
    condition: str
    operator: LogicalOperator
    action: str


def parse_arguments(raw_arguments: Sequence[str]) -> CliOptions:
    """Parse command-line arguments and reject unknown flags."""
    dry_run = False
    show_help = False
    explicit_paths: list[str] = []

    for argument in raw_arguments:
        if argument in HELP_FLAGS:
            show_help = True
        elif argument == DRY_RUN_FLAG:
            dry_run = True
        elif argument.startswith(OPTION_PREFIX):
            raise AutofixError(f"Unknown option: {argument}")
        else:
            explicit_paths.append(argument)

    if explicit_paths:
        target_paths = tuple(explicit_paths)
    else:
        target_paths = DEFAULT_PATHS

    return CliOptions(dry_run=dry_run, show_help=show_help, target_paths=target_paths)


def validate_target_paths(target_paths: Sequence[str]) -> None:
    """Ensure every requested file or directory exists before running ast-grep."""
    missing_paths: list[str] = []
    for raw_path in target_paths:
        if not Path(raw_path).exists():
            missing_paths.append(raw_path)

    if missing_paths:
        joined_paths = ", ".join(missing_paths)
        raise AutofixError(f"Target path does not exist: {joined_paths}")


def read_json_mapping(value: JsonValue, context: str) -> dict[str, JsonValue]:
    """Narrow a JSON value to a string-keyed dictionary."""
    if not isinstance(value, dict):
        raise AutofixError(f"Expected JSON object for {context}.")
    return value


def read_json_string(
    mapping: dict[str, JsonValue],
    key: str,
    context: str,
) -> str:
    """Read a required string field from a JSON object."""
    if key not in mapping:
        raise AutofixError(f"Missing required field '{key}' in {context}.")
    value = mapping[key]
    if not isinstance(value, str):
        raise AutofixError(f"Expected string for '{key}' in {context}.")
    return value


def read_json_int(
    mapping: dict[str, JsonValue],
    key: str,
    context: str,
) -> int:
    """Read a required integer field from a JSON object."""
    if key not in mapping:
        raise AutofixError(f"Missing required field '{key}' in {context}.")
    value = mapping[key]
    if not isinstance(value, int) or isinstance(value, bool):
        raise AutofixError(f"Expected integer for '{key}' in {context}.")
    return value


def parse_position(value: JsonValue, context: str) -> SourcePosition:
    """Decode an ast-grep start or end position object."""
    position_mapping = read_json_mapping(value, context)
    line_number = read_json_int(position_mapping, KEY_LINE, context)
    column_number = read_json_int(position_mapping, KEY_COLUMN, context)
    return SourcePosition(line=line_number, column=column_number)


def parse_violation(entry: JsonValue, entry_index: int) -> Violation:
    """Decode one ast-grep match object into a typed Violation."""
    entry_context = f"violation[{entry_index}]"
    entry_mapping = read_json_mapping(entry, entry_context)
    file_path = read_json_string(entry_mapping, KEY_FILE, entry_context)
    matched_text = read_json_string(entry_mapping, KEY_TEXT, entry_context)

    if KEY_RANGE not in entry_mapping:
        raise AutofixError(f"Missing required field '{KEY_RANGE}' in {entry_context}.")
    range_context = f"{entry_context}.{KEY_RANGE}"
    range_mapping = read_json_mapping(entry_mapping[KEY_RANGE], range_context)

    if KEY_START not in range_mapping:
        raise AutofixError(f"Missing required field '{KEY_START}' in {range_context}.")
    if KEY_END not in range_mapping:
        raise AutofixError(f"Missing required field '{KEY_END}' in {range_context}.")

    start_position = parse_position(
        range_mapping[KEY_START],
        f"{range_context}.{KEY_START}",
    )
    end_position = parse_position(
        range_mapping[KEY_END],
        f"{range_context}.{KEY_END}",
    )
    return Violation(
        file_path=file_path,
        text=matched_text,
        source_range=SourceRange(start=start_position, end=end_position),
    )


def decode_json_output(raw_output: str) -> list[Violation]:
    """Parse JSON scan output from ast-grep into typed Violation objects."""
    try:
        decoded_value = cast("JsonValue", json.loads(raw_output))
    except json.JSONDecodeError as error:
        raise AutofixError(f"Failed to parse ast-grep JSON output: {error}") from error

    if not isinstance(decoded_value, list):
        raise AutofixError("Expected ast-grep JSON output to be a list.")

    violations: list[Violation] = []
    for i, entry in enumerate(decoded_value):
        violations.append(parse_violation(entry, i))
    return violations


def run_scan(target_paths: Sequence[str]) -> list[Violation]:
    """Run ast-grep scan in JSON mode across the requested paths."""
    validate_target_paths(target_paths)
    command = [
        AST_GREP_COMMAND,
        AST_GREP_SCAN_SUBCOMMAND,
        AST_GREP_JSON_FLAG,
        *target_paths,
    ]
    completed = subprocess.run(
        command,
        capture_output=True,
        text=True,
        check=False,
    )

    allowed_exit_codes = (EXIT_SUCCESS, EXIT_VIOLATIONS_FOUND)
    if completed.returncode not in allowed_exit_codes:
        stderr_detail = completed.stderr.strip()
        raise AutofixError(
            f"ast-grep exited with code {completed.returncode}: {stderr_detail}"
        )

    stripped_output = completed.stdout.strip()
    if not stripped_output:
        stderr_detail = completed.stderr.strip()
        if stderr_detail:
            raise AutofixError(f"ast-grep failed without JSON output: {stderr_detail}")
        return []

    return decode_json_output(stripped_output)


def build_shorthand_expression(
    expression_kind: ExpressionKind,
    condition: str,
    trailing_text: str,
) -> ShorthandExpression | None:
    """Split the operator and action following a closed test expression."""
    if trailing_text.startswith(AND_OPERATOR):
        action_text = trailing_text[TOKEN_WIDTH:].strip()
        return ShorthandExpression(
            kind=expression_kind,
            condition=condition,
            operator=AND_OPERATOR,
            action=action_text,
        )
    if trailing_text.startswith(OR_OPERATOR):
        action_text = trailing_text[TOKEN_WIDTH:].strip()
        return ShorthandExpression(
            kind=expression_kind,
            condition=condition,
            operator=OR_OPERATOR,
            action=action_text,
        )
    return None


def parse_shorthand(source_text: str) -> ShorthandExpression | None:
    """Parse a shorthand [[ ]] or (( )) test chain into structured parts."""
    stripped_text = source_text.strip()

    if stripped_text.startswith(BRACKET_OPEN):
        open_token = BRACKET_OPEN
        close_token = BRACKET_CLOSE
        expression_kind: ExpressionKind = EXPRESSION_KIND_BRACKET
    elif stripped_text.startswith(ARITHMETIC_OPEN):
        open_token = ARITHMETIC_OPEN
        close_token = ARITHMETIC_CLOSE
        expression_kind = EXPRESSION_KIND_ARITHMETIC
    else:
        return None

    nesting_depth = INITIAL_DEPTH
    text_length = len(stripped_text)
    i = 0
    while i < text_length:
        token_slice = stripped_text[i : i + TOKEN_WIDTH]
        if token_slice == open_token:
            nesting_depth += STEP_ONE
            i += TOKEN_WIDTH
        elif token_slice == close_token:
            nesting_depth -= STEP_ONE
            i += TOKEN_WIDTH
            if nesting_depth == INITIAL_DEPTH:
                trailing_text = stripped_text[i:].strip()
                condition_end = i - TOKEN_WIDTH
                inner_condition = stripped_text[TOKEN_WIDTH:condition_end].strip()
                return build_shorthand_expression(
                    expression_kind,
                    inner_condition,
                    trailing_text,
                )
        else:
            i += STEP_ONE

    return None


def build_replacement(indent: str, expression: ShorthandExpression) -> str:
    """Format a ShorthandExpression as a multi-line if/then/fi block."""
    body_indent = indent + INDENT_STEP

    if expression.kind == EXPRESSION_KIND_BRACKET:
        if expression.operator == AND_OPERATOR:
            condition_clause = f"[[ {expression.condition} ]]"
        else:
            # Wrap the negated condition in parentheses so compound tests invert cleanly.
            condition_clause = f"[[ ! ({expression.condition}) ]]"
        header_line = f"{indent}if {condition_clause}; then"
    else:
        if expression.operator == AND_OPERATOR:
            header_line = f"{indent}if (( {expression.condition} )); then"
        else:
            header_line = f"{indent}if ! (( {expression.condition} )); then"

    body_line = f"{body_indent}{expression.action}"
    footer_line = f"{indent}fi"
    return f"{header_line}{NEWLINE}{body_line}{NEWLINE}{footer_line}"


def resolve_indent(source_line: str, start_column: int) -> str:
    """Return leading whitespace for the line that contains a matched expression."""
    prefix = source_line[:start_column]
    if prefix.strip():
        leading_space_count = len(source_line) - len(source_line.lstrip())
        return SPACE_CHARACTER * leading_space_count
    return prefix


def print_dry_run_preview(violation: Violation, replacement: str) -> None:
    """Print before and after lines for a dry-run autofix preview."""
    display_line_number = violation.source_range.start.line + LINE_NUMBER_OFFSET
    print(f"{NEWLINE}  {violation.file_path}:{display_line_number}")
    print(f"  BEFORE: {violation.text!r}")
    for replacement_line in replacement.splitlines():
        print(f"  AFTER:  {replacement_line}")


def violation_start_line(violation: Violation) -> int:
    """Return the starting line index of a violation for sorting."""
    return violation.source_range.start.line


def fix_file(
    file_path_text: str,
    violations: Sequence[Violation],
    dry_run: bool,
) -> None:
    """Rewrite all parseable shorthand violations in one shell file."""
    target_path = Path(file_path_text)
    file_lines = target_path.read_text(encoding="utf-8").splitlines(keepends=True)

    # Apply fixes from bottom to top so earlier edits keep later line numbers intact.
    ordered_violations = sorted(violations, key=violation_start_line, reverse=True)

    file_changed = False
    for violation in ordered_violations:
        start_line = violation.source_range.start.line
        end_line = violation.source_range.end.line
        start_column = violation.source_range.start.column

        parsed_expression = parse_shorthand(violation.text)
        if parsed_expression is None:
            print(
                f"  warning: could not parse; skipping: {violation.text!r}",
                file=sys.stderr,
            )
            continue

        indent = resolve_indent(file_lines[start_line], start_column)
        replacement = build_replacement(indent, parsed_expression)

        if dry_run:
            print_dry_run_preview(violation, replacement)
            continue

        # Store the full block as one element because str.join assembles the output.
        replacement_text = f"{indent}{replacement.lstrip()}{NEWLINE}"
        file_lines[start_line : end_line + STEP_ONE] = [replacement_text]
        file_changed = True

    if file_changed:
        _ = target_path.write_text(EMPTY_STRING.join(file_lines), encoding="utf-8")


def group_violations_by_file(
    violations: Sequence[Violation],
) -> dict[str, list[Violation]]:
    """Group ast-grep violations by their file path."""
    grouped: dict[str, list[Violation]] = {}
    for violation in violations:
        grouped.setdefault(violation.file_path, []).append(violation)
    return grouped


def format_fix_label(fix_count: int) -> str:
    """Return the singular or plural fix label for a count."""
    if fix_count == SINGLE_FIX_COUNT:
        return "fix"
    return "fixes"


def run_autofix(options: CliOptions) -> int:
    """Execute the scan and apply or preview replacements."""
    violations = run_scan(options.target_paths)
    if not violations:
        print("ast-grep did not report any style violations.")
        return EXIT_SUCCESS

    violation_count = len(violations)
    if options.dry_run:
        print(f"Found {violation_count} violation(s) in dry run (files unchanged):")
    else:
        print(f"Found {violation_count} violation(s); applying fixes.")

    violations_by_file = group_violations_by_file(violations)
    for file_path_text, file_violations in sorted(violations_by_file.items()):
        fix_count = len(file_violations)
        fix_label = format_fix_label(fix_count)
        print(f"  {file_path_text}: {fix_count} {fix_label}")
        fix_file(file_path_text, file_violations, options.dry_run)

    if not options.dry_run:
        print("Completed fixes. Run 'make shell-lint' to verify.")

    return EXIT_SUCCESS


def main(raw_arguments: Sequence[str] | None = None) -> int:
    """Parse CLI arguments, run autofix, and report operational errors."""
    if raw_arguments is None:
        argument_list: Sequence[str] = sys.argv[1:]
    else:
        argument_list = raw_arguments

    try:
        options = parse_arguments(argument_list)
    except AutofixError as error:
        print(f"error: {error}", file=sys.stderr)
        print(USAGE_TEXT, file=sys.stderr)
        return EXIT_USAGE_ERROR

    if options.show_help:
        print(USAGE_TEXT)
        return EXIT_SUCCESS

    try:
        return run_autofix(options)
    except AutofixError as error:
        print(f"error: {error}", file=sys.stderr)
        return EXIT_FAILURE


if __name__ == "__main__":
    raise SystemExit(main())
