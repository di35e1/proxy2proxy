#!/usr/bin/env python3
import getpass
import socket
import struct
import sys


def recv_exact(sock, n):
    data = b""
    while len(data) < n:
        chunk = sock.recv(n - len(data))
        if not chunk:
            raise EOFError("connection closed")
        data += chunk
    return data


def read_socks_addr(sock):
    atyp = recv_exact(sock, 1)[0]
    if atyp == 1:
        addr = socket.inet_ntoa(recv_exact(sock, 4))
    elif atyp == 3:
        length = recv_exact(sock, 1)[0]
        addr = recv_exact(sock, length).decode("ascii")
    elif atyp == 4:
        addr = socket.inet_ntop(socket.AF_INET6, recv_exact(sock, 16))
    else:
        raise ValueError(f"unknown ATYP {atyp}")
    port = struct.unpack("!H", recv_exact(sock, 2))[0]
    return addr, port


def dns_query(name="example.com"):
    qname = b"".join(bytes([len(part)]) + part.encode("ascii") for part in name.split(".")) + b"\x00"
    return struct.pack("!HHHHHH", 0x1234, 0x0100, 1, 0, 0, 0) + qname + struct.pack("!HH", 1, 1)


def main():
    if len(sys.argv) < 3:
        print("usage: socks5-udp-test.py HOST PORT [USER]", file=sys.stderr)
        return 2

    host = sys.argv[1]
    port = int(sys.argv[2])
    user = sys.argv[3] if len(sys.argv) > 3 else ""
    password = getpass.getpass("SOCKS password (empty if none): ") if user else ""

    with socket.create_connection((host, port), timeout=5) as tcp:
        tcp.settimeout(5)
        if user:
            tcp.sendall(b"\x05\x01\x02")
        else:
            tcp.sendall(b"\x05\x01\x00")

        ver, method = recv_exact(tcp, 2)
        if ver != 5 or method == 0xFF:
            print(f"no acceptable auth method: ver={ver} method={method}")
            return 1

        if method == 2:
            user_b = user.encode()
            pass_b = password.encode()
            tcp.sendall(b"\x01" + bytes([len(user_b)]) + user_b + bytes([len(pass_b)]) + pass_b)
            auth_ver, status = recv_exact(tcp, 2)
            if auth_ver != 1 or status != 0:
                print(f"auth failed: ver={auth_ver} status={status}")
                return 1
        elif method != 0:
            print(f"server chose unsupported auth method {method}")
            return 1

        # UDP ASSOCIATE with DST 0.0.0.0:0.
        tcp.sendall(b"\x05\x03\x00\x01\x00\x00\x00\x00\x00\x00")
        ver, rep, _rsv = recv_exact(tcp, 3)
        if ver != 5:
            print(f"bad reply version {ver}")
            return 1
        relay_addr, relay_port = read_socks_addr(tcp)
        if rep != 0:
            print(f"UDP ASSOCIATE rejected: REP={rep}")
            return 1

        if relay_addr in ("0.0.0.0", "::"):
            relay_addr = host
        print(f"UDP ASSOCIATE accepted: relay {relay_addr}:{relay_port}")

        udp = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
        udp.settimeout(5)
        header = b"\x00\x00\x00\x01" + socket.inet_aton("1.1.1.1") + struct.pack("!H", 53)
        udp.sendto(header + dns_query(), (relay_addr, relay_port))
        data, _ = udp.recvfrom(4096)

    if len(data) < 10:
        print("short UDP response")
        return 1
    atyp = data[3]
    if atyp == 1:
        dns = data[10:]
    elif atyp == 3:
        dns = data[5 + data[4] + 2:]
    elif atyp == 4:
        dns = data[22:]
    else:
        print(f"bad UDP response ATYP {atyp}")
        return 1

    if len(dns) >= 4 and dns[:2] == b"\x12\x34" and (dns[2] & 0x80):
        print("UDP relay works: DNS response received")
        return 0

    print("UDP response received, but it is not the expected DNS response")
    return 1


if __name__ == "__main__":
    raise SystemExit(main())
