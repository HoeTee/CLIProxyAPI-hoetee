from socket import SHUT_WR, create_connection
from socketserver import BaseRequestHandler, ThreadingTCPServer
from threading import Thread


def forward(source, target):
    try:
        while data := source.recv(65536):
            target.sendall(data)
    except OSError:
        pass
    finally:
        try:
            target.shutdown(SHUT_WR)
        except OSError:
            pass


class Relay(BaseRequestHandler):
    def handle(self):
        try:
            target = create_connection(('gateway', 8317))
        except OSError:
            return

        with target:
            request = Thread(target=forward, args=(self.request, target), daemon=True)
            request.start()
            forward(target, self.request)
            request.join()


class RelayServer(ThreadingTCPServer):
    allow_reuse_address = True
    daemon_threads = True


if __name__ == '__main__':
    with RelayServer(('0.0.0.0', 8317), Relay) as server:
        server.serve_forever()
