#!/usr/bin/env python3
"""极简 Source RCON 客户端：用来在验收脚本里向官方 26.1.2 服务端查询玩家位置等。"""
import os, socket, struct, sys

def pkt(rid, typ, body):
    b = body.encode('utf-8')
    return struct.pack('<iii', len(b) + 10, rid, typ) + b + b'\x00\x00'

def recv_pkt(s):
    hdr = b''
    while len(hdr) < 4:
        c = s.recv(4 - len(hdr))
        if not c: raise EOFError
        hdr += c
    n = struct.unpack('<i', hdr)[0]
    data = b''
    while len(data) < n:
        c = s.recv(n - len(data))
        if not c: raise EOFError
        data += c
    rid, typ = struct.unpack('<ii', data[:8])
    return rid, typ, data[8:-2].decode('utf-8', 'replace')

def query(cmd, password=None, host=None, port=None):
    password = password or os.environ.get('RCON_PASSWORD', '')
    host = host or os.environ.get('RCON_HOST', '127.0.0.1')
    port = int(os.environ.get('RCON_PORT', '25575')) if port is None else port
    s = socket.create_connection((host, port), timeout=3)
    s.sendall(pkt(1, 3, password))
    rid, typ, body = recv_pkt(s)
    if rid == -1: raise RuntimeError('RCON 认证失败')
    s.sendall(pkt(2, 2, cmd))
    rid, typ, body = recv_pkt(s)
    s.close()
    return body

if __name__ == '__main__':
    print(query(' '.join(sys.argv[1:]) if len(sys.argv) > 1 else 'list'))
