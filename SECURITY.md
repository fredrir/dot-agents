# Security policy

## Supported versions

Security fixes land on `main` and in the latest tagged release. Older releases
are not maintained.

## Reporting a vulnerability

Do not open a public issue. Use GitHub's private vulnerability reporting for
this repository:

https://github.com/fredrir/dot-agents/security/advisories/new

Include the affected version or commit, platform, a reproduction, and the
impact you believe the issue has. Reports are acknowledged as soon as possible;
please allow time for a fix and coordinated disclosure before publishing
details.

## Scope

dot-agents runs local agents that execute shell commands, edit files, and talk
to model providers. Reports about sandbox or approval bypasses, credential or
state leakage, unsafe handling of untrusted model/provider output, and
supply-chain problems in the build and release pipeline are in scope.
