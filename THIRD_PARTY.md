# Third-party software

forcey does not bundle Microsoft Sysinternals Handle.

When the final force level is required, forcey downloads the appropriate Handle executable from Microsoft's official Sysinternals endpoint, verifies its Microsoft Authenticode signature, and stores it under `%LOCALAPPDATA%\forcey\bin`.

Handle is used only to identify which processes still hold the remaining targets. Forcey no longer closes raw handles automatically. Eligible applications are terminated only after a separate user confirmation, while protected processes are never terminated.

Sysinternals Handle is distributed under Microsoft's own license terms.

The packaged sparkle icon is original Forcey artwork made from simple geometric paths. It does not include or derive from Microsoft Segoe UI Emoji, Google Material Symbols, or another third-party icon set.
