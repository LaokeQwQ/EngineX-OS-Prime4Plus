#!/usr/bin/env python3
import socket, struct, time
magic=b'Qspt1WmJOL'; name=b'python-prodj-link'.ljust(20,b'\0')
s=socket.socket(socket.AF_INET,socket.SOCK_DGRAM)
time.sleep(3)
for command in (0x10,0x20,0x01):
    p=bytearray(0x2c); p[:10]=magic; p[10]=0x2a; p[11:31]=name; p[31]=1; p[33]=5
    p[34:36]=struct.pack('>H',8); p[36:40]=struct.pack('>I',4); p[40:44]=struct.pack('>I',command)
    s.sendto(p,('10.77.0.1',50001)); print(f'sent 0x2a command=0x{command:x} target=4', flush=True); time.sleep(1)
