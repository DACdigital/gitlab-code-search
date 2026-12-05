# A private key lying untracked in the working tree (body is random bytes).
mkdir -p "$1"
python3 - "$1/deploy_key" <<'PY'
import base64, os, sys, textwrap
kind = "OPENSSH " + "PRIVATE KEY"
body = "\n".join(textwrap.wrap(base64.b64encode(os.urandom(300)).decode(), 70))
open(sys.argv[1], "w").write(f"-----BEGIN {kind}-----\n{body}\n-----END {kind}-----\n")
PY
