<!-- key: tool.bash.description -->
Run a bash command in the working directory and return its combined stdout and stderr. Each call starts a fresh shell, so cd and exported variables do not persist. Stdin is empty, so interactive prompts fail. Long output is truncated and saved to a file named in the result.

<!-- key: tool.bash.arg.command -->
Command to run with bash -c

<!-- key: tool.bash.arg.timeout -->
Timeout in seconds, default 120, max 600

<!-- key: tool.write.description -->
Write content to a file, replacing it if it exists. Missing parent directories are created. Prefer edit for changes to existing files.

<!-- key: tool.write.arg.path -->
File path, absolute or relative to the working directory

<!-- key: tool.write.arg.content -->
Full file content

<!-- key: tool.edit.description -->
Replace exact text in a file. old_string must match the file byte for byte and occur exactly once unless replace_all is set; include surrounding lines to make it unique. Returns a diff of the change.

<!-- key: tool.edit.arg.path -->
File path, absolute or relative to the working directory

<!-- key: tool.edit.arg.old_string -->
Exact text to replace, including whitespace and indentation

<!-- key: tool.edit.arg.new_string -->
Replacement text

<!-- key: tool.edit.arg.replace_all -->
Replace every occurrence instead of requiring a unique match

<!-- key: tool.read.description -->
Read a text file. Lines are numbered like cat -n. Returns up to 2000 lines starting at offset; use offset and limit to page through larger files. Lines longer than 2000 characters are truncated. Directories, binary files and other non-regular files such as devices and FIFOs are rejected.

<!-- key: tool.read.arg.path -->
File path, absolute or relative to the working directory

<!-- key: tool.read.arg.offset -->
1-based line number to start from

<!-- key: tool.read.arg.limit -->
Maximum number of lines to return, default 2000

<!-- key: tool.grep.description -->
Search file contents with a regular expression. Respects .gitignore and skips binary files. Returns matching lines as path:line:text, with paths relative to the search path, up to 200 matches.

<!-- key: tool.grep.arg.pattern -->
Regular expression to search for

<!-- key: tool.grep.arg.path -->
File or directory to search, default the working directory

<!-- key: tool.grep.arg.glob -->
Only search files matching this glob, such as *.go or src/**/*.ts

<!-- key: tool.grep.arg.ignore_case -->
Match case-insensitively

<!-- key: tool.glob.description -->
Find files whose path relative to the search directory matches a glob pattern. Supports ** for any number of directories and {a,b} alternatives. Respects .gitignore. Returns sorted paths, up to 500.

<!-- key: tool.glob.arg.pattern -->
Glob pattern such as **/*.go or src/*.{ts,tsx}

<!-- key: tool.glob.arg.path -->
Directory to search, default the working directory

<!-- key: tool.ls.description -->
List the entries of one directory, sorted by name, with directories marked by a trailing slash. Not recursive; use glob to find files in subdirectories.

<!-- key: tool.ls.arg.path -->
Directory to list, default the working directory
