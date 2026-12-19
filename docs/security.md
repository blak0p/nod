# Security notes

nod protects against *accidental* leakage by an honest agent. It is not a
defence against a malicious agent. The declared limits are in the
[README](../README.md#limits).

## Platform notes

Input protection depends on the OS and is not tested on macOS or Windows. On
macOS, WebKit turns on Secure Event Input by itself while a password field has
focus in a key window; nod does not call it. On Windows, UIPI and integrity
levels stop lower-integrity processes from reaching a higher one, but the nod
window runs at the user's normal level, so another process of the same user is
not blocked. Sources and caveats:
[odd/research/nod-v0.2-input-protection.md](../odd/research/nod-v0.2-input-protection.md).
