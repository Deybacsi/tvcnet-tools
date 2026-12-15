# SPDX-License-Identifier: GPL-3.0-or-later
# A PC oldali kliens a tests/listen.ras-hoz: kapcsolódik a TVC-hez (az emulált TVCnet LISTEN portjára), küld egy
# szöveget, kiolvassa a választ, kipróbálja, hogy egy második kliens nem jut be, aztán bont.
# Használat: python3 listen_client.py <port> <eredményfájl>
import socket
import sys
import time

port = int(sys.argv[1])
result = {}

# A TVC program előbb elindul, aztán kezd figyelni: addig próbálkozunk.
sock = None
for _ in range(600):
    try:
        sock = socket.create_connection(("127.0.0.1", port), timeout=1)
        break
    except OSError:
        time.sleep(0.05)
if sock is None:
    open(sys.argv[2], "w").write("nem sikerult kapcsolodni\n")
    sys.exit(1)

sock.settimeout(30)
sock.sendall(b"hello TVC")
answer = b""
while not answer.endswith(b"hello TVC"):
    chunk = sock.recv(256)
    if not chunk:
        break
    answer += chunk
result["answer"] = answer.decode("latin-1")

# Egy második kliens: a TVCnet nem engedheti be (elutasítja vagy azonnal bontja).
try:
    second = socket.create_connection(("127.0.0.1", port), timeout=2)
    second.settimeout(2)
    try:
        data = second.recv(16)
        result["second"] = "bontva" if data == b"" else "adatot kapott"
    except socket.timeout:
        result["second"] = "nyitva maradt"
    second.close()
except OSError:
    result["second"] = "elutasitva"

sock.close()
open(sys.argv[2], "w").write("".join(f"{k}={v}\n" for k, v in result.items()))
