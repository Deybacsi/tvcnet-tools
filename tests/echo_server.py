# SPDX-License-Identifier: GPL-3.0-or-later
# TCP echo szerver a 127.0.0.1-en a tests/run_tests.sh-hoz: mindent visszaküld, amit kap.
# Használat: python3 echo_server.py <port>
import socketserver
import sys


class Echo(socketserver.BaseRequestHandler):
    def handle(self):
        while data := self.request.recv(4096):
            self.request.sendall(data)


socketserver.ThreadingTCPServer.allow_reuse_address = True
with socketserver.ThreadingTCPServer(("127.0.0.1", int(sys.argv[1])), Echo) as server:
    server.serve_forever()
