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


def udp_header_ip(ip, port):
    return b"\x00\x00\x00\x01" + socket.inet_aton(ip) + struct.pack("!H", port)


def udp_header_domain(domain, port):
    encoded = domain.encode("ascii")
    return b"\x00\x00\x00\x03" + bytes([len(encoded)]) + encoded + struct.pack("!H", port)


def strip_udp_header(data):
    if len(data) < 4:
        raise ValueError("short UDP response")
    atyp = data[3]
    if atyp == 1:
        return data[10:]
    if atyp == 3:
        return data[5 + data[4] + 2:]
    if atyp == 4:
        return data[22:]
    raise ValueError(f"bad UDP response ATYP {atyp}")


def dns_query(name="example.com"):
    qname = b"".join(bytes([len(part)]) + part.encode("ascii") for part in name.split(".")) + b"\x00"
    return struct.pack("!HHHHHH", 0x1234, 0x0100, 1, 0, 0, 0) + qname + struct.pack("!HH", 1, 1)


def check_dns(payload):
    return len(payload) >= 4 and payload[:2] == b"\x12\x34" and (payload[2] & 0x80)


def stun_request():
    transaction = bytes.fromhex("00112233445566778899aabb")
    return struct.pack("!HHI", 0x0001, 0, 0x2112A442) + transaction, transaction


def check_stun(payload, transaction):
    return (
        len(payload) >= 20
        and payload[:2] == b"\x01\x01"
        and payload[4:8] == bytes.fromhex("2112a442")
        and payload[8:20] == transaction
    )


def run_check(name, udp, relay, packet, checker):
    udp.sendto(packet, relay)
    data, _ = udp.recvfrom(4096)
    payload = strip_udp_header(data)
    ok = checker(payload)
    print(f"{name}: {'OK' if ok else 'BAD RESPONSE'}")
    return ok


def main():
    if len(sys.argv) < 3:
        print("usage: socks5-udp-checks.py HOST PORT [USER]", file=sys.stderr)
        return 2

    host = sys.argv[1]
    port = int(sys.argv[2])
    user = sys.argv[3] if len(sys.argv) > 3 else ""
    password = getpass.getpass("SOCKS password (empty if none): ") if user else ""

    with socket.create_connection((host, port), timeout=5) as tcp:
        tcp.settimeout(5)
        tcp.sendall(b"\x05\x01\x02" if user else b"\x05\x01\x00")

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

        tcp.sendall(b"\x05\x03\x00\x01\x00\x00\x00\x00\x00\x00")
        ver, rep, _rsv = recv_exact(tcp, 3)
        relay_addr, relay_port = read_socks_addr(tcp)
        if ver != 5 or rep != 0:
            print(f"UDP ASSOCIATE rejected: ver={ver} REP={rep}")
            return 1
        if relay_addr in ("0.0.0.0", "::"):
            relay_addr = host
        relay = (relay_addr, relay_port)
        print(f"UDP ASSOCIATE accepted: relay {relay_addr}:{relay_port}")

        udp = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
        udp.settimeout(5)

        results = []
        results.append(run_check(
            "DNS via IP target",
            udp,
            relay,
            udp_header_ip("1.1.1.1", 53) + dns_query(),
            check_dns,
        ))
        results.append(run_check(
            "DNS via domain target",
            udp,
            relay,
            udp_header_domain("one.one.one.one", 53) + dns_query(),
            check_dns,
        ))

        stun_packet, transaction = stun_request()
        results.append(run_check(
            "STUN via domain target",
            udp,
            relay,
            udp_header_domain("stun.l.google.com", 19302) + stun_packet,
            lambda payload: check_stun(payload, transaction),
        ))

    return 0 if all(results) else 1


if __name__ == "__main__":
    raise SystemExit(main())
