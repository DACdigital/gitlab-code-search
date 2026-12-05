# Helpers for the secrets fixtures. The fake secrets are generated at test time, so this
# repo never contains a string that looks like a real secret.
new_repo() { git init -q "$1" && git -C "$1" config user.email fixture@example.invalid && git -C "$1" config user.name fixture; }
fake_pat() { python3 -c 'import random,string;print("glpat-"+"".join(random.choice(string.ascii_letters+string.digits) for _ in range(20)))'; }
