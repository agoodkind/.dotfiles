
# Security Sensitive Data Handling

- Store keys and tokens in environment variables or file references only unless explicitly directed otherwise by the user.
- Reference sensitive data by variable name or file path in all output
- Keep secret values out of chat, logs, and displayed output.
- When signing macOS applications, look for Developer ID certificates in `~/.secrets/dev-certs/`.
