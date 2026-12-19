#!/usr/bin/env python3
import logging
import signal
import time
from prodj.core.prodj import ProDj

logging.basicConfig(level=logging.INFO, format='%(asctime)s %(levelname)s %(message)s')
p = ProDj()
running = True
requested = False

def show(n):
    for c in p.cl.clients:
        if c.player_number == n:
            logging.info('peer player=%s model=%s ip=%s bpm=%s pitch=%s beat=%s beat_count=%s state=%s', c.player_number, c.model, c.ip_addr, c.bpm, c.actual_pitch, c.beat, c.beat_count, sorted(c.state))

def dump_rows(request, player, slot, sort_mode, reply):
    logging.info('browse rows request=%s player=%s slot=%s sort=%s count=%s', request, player, slot, sort_mode, len(reply))
    for row in reply[:2]:
        logging.info('browse row fields=%s row=%r', len(row.get('args', [])), row)

def on_keepalive(n):
    global requested
    logging.info('keepalive player=%s clients=%s', n, [(c.player_number, c.model, c.ip_addr) for c in p.cl.clients])
    if n == 4 and not requested:
        requested = True
        p.data.get_root_menu(4, 'usb', lambda req, player, slot, reply: logging.info('engine root reply entries=%s', len(reply)))
        p.data.get_titles(4, 'usb', 'default', dump_rows)
        for tid in (1, 2):
            p.data.get_metadata(4, 'usb', tid, lambda req, player, slot, track, reply: logging.info('engine metadata track=%s reply=%r', track, reply))
            p.data.get_track_info(4, 'usb', tid, lambda req, player, slot, track, reply: logging.info('engine track_info track=%s reply=%r', track, reply))
            p.data.get_waveform(4, 'usb', tid, lambda req, player, slot, track, reply: logging.info('engine waveform track=%s bytes=%s', track, None if reply is None else len(reply)))
            p.data.get_preview_waveform(4, 'usb', tid, lambda req, player, slot, track, reply: logging.info('engine preview_waveform track=%s bytes=%s', track, None if reply is None else len(reply)))
            p.data.get_color_waveform(4, 'usb', tid, lambda req, player, slot, track, reply: logging.info('engine color_waveform track=%s bytes=%s', track, None if reply is None else len(reply)))
            p.data.get_beatgrid(4, 'usb', tid, lambda req, player, slot, track, reply: logging.info('engine beatgrid track=%s entries=%s', track, None if reply is None else len(reply)))
        for aid in (1, 2):
            p.data.get_artwork(4, 'usb', aid, lambda req, player, slot, art, reply: logging.info('engine artwork id=%s bytes=%s', art, None if reply is None else len(reply)))

def on_change(n):
    show(n)

p.set_client_keepalive_callback(on_keepalive)
p.set_client_change_callback(on_change)
p.start()
_parse_list = p.data.dbc.parse_list
_parse_payload = p.data.dbc.parse_metadata_payload
def parse_payload_with_wire_log(args):
    logging.info('raw browse row fields=%s args=%r', len(args), args)
    return _parse_payload(args)
p.data.dbc.parse_metadata_payload = parse_payload_with_wire_log
def parse_list_with_wire_log(data):
    for packet in data:
        if packet.get('type') == 'menu_item':
            logging.info('raw browse menu item fields=%s args=%r', len(packet.get('args', [])), packet.get('args'))
    return _parse_list(data)
p.data.dbc.parse_list = parse_list_with_wire_log
deadline = time.time() + 5
while p.own_ip is None and time.time() < deadline:
    time.sleep(0.05)
p.vcdj_set_player_number(5)
p.vcdj_enable()
logging.info('python-prodj-link virtual CDJ started as player 5')

def stop(*_):
    global running
    running = False

signal.signal(signal.SIGTERM, stop)
signal.signal(signal.SIGINT, stop)
while running:
    time.sleep(0.25)
p.stop()
