"""Constants of the motif integration."""

from typing import Final

DOMAIN: Final = "motif"

# The certificate the user confirmed by hand: its SHA-256 as hex, and as PEM when it
# is the server's own authority. Both are absent when the system trusts the server.
CONF_FINGERPRINT: Final = "fingerprint"
CONF_AUTHORITY: Final = "authority"
