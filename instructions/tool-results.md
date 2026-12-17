<!-- key: tool.arg.path_required -->
path required

<!-- key: tool.arg.pattern_required -->
pattern required

<!-- key: tool.cancelled -->
{{.Tool}} cancelled: {{.Err}}

<!-- key: tool.bash.command_required -->
command required

<!-- key: tool.bash.start_failed -->
start bash: {{.Err}}

<!-- key: tool.bash.timed_out -->
timed out after {{.Seconds}}s

<!-- key: tool.bash.cancelled -->
cancelled

<!-- key: tool.bash.failed -->
bash: {{.Err}}

<!-- key: tool.bash.more_bytes_discarded -->
[{{.Count}} more bytes discarded]

<!-- key: tool.bash.exit_code -->
exit code {{.Code}}

<!-- key: tool.bash.no_output -->
no output

<!-- key: tool.workspace.truncated -->
[truncated: {{.KeptLines}} of {{.TotalLines}} lines, {{.KeptBytes}} of {{.TotalBytes}} bytes]

<!-- key: tool.workspace.truncated_items -->
[truncated: {{.Limit}} of {{.Total}} {{.Noun}}]

<!-- key: tool.workspace.not_found -->
{{.Noun}} not found: {{.Path}}

<!-- key: tool.workspace.permission_denied -->
permission denied: {{.Path}}

<!-- key: tool.workspace.is_directory -->
is a directory: {{.Path}}

<!-- key: tool.workspace.not_regular_file -->
not a regular file: {{.Path}} ({{.Kind}})

<!-- key: tool.workspace.file_too_large -->
file too large: {{.Path}} ({{.Size}} bytes; limit {{.Limit}} bytes)

<!-- key: tool.workspace.not_directory -->
not a directory: {{.Path}}

<!-- key: tool.spill.truncated -->
[truncated: {{.KeptLines}} of {{.TotalLines}} lines, {{.KeptBytes}} of {{.TotalBytes}} bytes; full output: {{.Path}}]

<!-- key: tool.write.wrote -->
wrote {{.Path}} ({{.Lines}})

<!-- key: tool.edit.old_string_required -->
old_string required

<!-- key: tool.edit.identical -->
old_string and new_string are identical

<!-- key: tool.edit.not_found -->
old_string not found in {{.Path}}

<!-- key: tool.edit.multiple_matches -->
old_string matches {{.Count}} times in {{.Path}}

<!-- key: tool.edit.edited -->
edited {{.Path}}

<!-- key: tool.edit.edited_with_replacements -->
edited {{.Path}} ({{.Count}} replacements)

<!-- key: tool.read.negative_offset -->
offset and limit must not be negative

<!-- key: tool.read.binary_file -->
binary file: {{.Path}}

<!-- key: tool.read.empty_file -->
empty file

<!-- key: tool.read.offset_not_reached -->
offset {{.Offset}} not reached within the {{.MiB}} MiB read limit

<!-- key: tool.read.offset_past_eof -->
offset {{.Offset}} past end of file ({{.Lines}})

<!-- key: tool.read.limit_stopped -->
[lines {{.Start}}-{{.End}}; stopped at the {{.MiB}} MiB read limit; file continues]

<!-- key: tool.read.lines_range -->
[lines {{.Start}}-{{.End}} of {{.Total}}]

<!-- key: tool.arg.invalid_glob -->
invalid glob: {{.Glob}}

<!-- key: tool.no_matches -->
no matches

<!-- key: tool.grep.truncated_matches -->
[truncated at {{.Limit}} matches]

<!-- key: tool.list.empty -->
empty directory
