#!/usr/bin/env python3
"""Телефонный профиль PipeWire для Сёмы. Сокет доступен только на хосте."""

import argparse
import json
import os
from pathlib import Path
import re
import select
import signal
import socketserver
import subprocess
import threading
import time
import uuid


TELEPHONY = "org.pipewire.Telephony"
ROOT = "/org/pipewire/Telephony"
CALL = TELEPHONY + ".Call1"
GATEWAY = TELEPHONY + ".AudioGateway1"
TRANSPORT = TELEPHONY + ".AudioGatewayTransport1"
HFP_GATEWAY_UUID = "0000111f-0000-1000-8000-00805f9b34fb"
RATE = 24000
MAX_QUEUE = 12 * 960


class Unavailable(Exception):
    pass


class PipeWire:
    def __init__(self, device):
        self.device = device

    def state(self):
        import dbus

        system = dbus.SystemBus(private=True)
        try:
            phone = system.get_object("org.bluez", self.device)
            props = dbus.Interface(phone, "org.freedesktop.DBus.Properties")
            properties = props.GetAll("org.bluez.Device1", timeout=2)
            if not properties.get("Paired") or not properties.get("Connected"):
                return "", []
        finally:
            system.close()
        bus = dbus.SessionBus(private=True)
        try:
            manager = dbus.Interface(bus.get_object(TELEPHONY, ROOT), "org.freedesktop.DBus.ObjectManager")
            for path, interfaces in manager.GetManagedObjects(timeout=2).items():
                gateway = interfaces.get(GATEWAY, {})
                if not gateway.get("Address") or gateway["Address"].upper() != properties.get("Address", "").upper():
                    continue
                calls = dbus.Interface(bus.get_object(TELEPHONY, path), "org.ofono.VoiceCallManager")
                return str(path), [(str(call), str(p.get("State", "")), str(p.get("LineIdentification", "")))
                                   for call, p in calls.GetCalls(timeout=2).items()]
            return "", []
        finally:
            bus.close()

    def invoke(self, path, interface, method, *args):
        import dbus

        bus = dbus.SessionBus(private=True)
        try:
            return dbus.Interface(bus.get_object(TELEPHONY, path), interface).get_dbus_method(method)(*args, timeout=8)
        finally:
            bus.close()

    def reconnect(self):
        import dbus

        while True:
            try:
                modem, _ = self.state()
                if not modem:
                    bus = dbus.SystemBus(private=True)
                    try:
                        device = bus.get_object("org.bluez", self.device)
                        props = dbus.Interface(device, "org.freedesktop.DBus.Properties")
                        if props.Get("org.bluez.Device1", "Paired", timeout=2):
                            dbus.Interface(device, "org.bluez.Device1").ConnectProfile(HFP_GATEWAY_UUID, timeout=10)
                    finally:
                        bus.close()
            except dbus.DBusException:
                # The selected phone may be out of range or Bluetooth may be restarting.
                pass
            time.sleep(15)


class Bridge:
    def __init__(self, phone, capture, playback):
        self.phone = phone
        self.capture, self.playback = capture, playback
        self.lock = threading.Lock()
        self.media = threading.Lock()
        self.identities = {}

    def snapshot(self):
        modem, calls = self.phone.state()
        self.identities = {path: self.identities.get(path) or uuid.uuid4().hex for path, _, _ in calls}
        return modem, {self.identities[path]: (path, state, number) for path, state, number in calls}

    def status(self):
        with self.lock:
            modem, calls = self.snapshot()
            return {"connected": bool(modem), "audio_configured": bool(self.capture and self.playback),
                    "calls": [{"id": key, "state": state, "number": number}
                              for key, (_, state, number) in calls.items()]}

    def command(self, action, call_id, number):
        with self.lock:
            modem, calls = self.snapshot()
            if not modem:
                raise Unavailable("Телефонный профиль отключён")
            if action == "dial":
                if calls:
                    raise Unavailable("Телефон уже занят")
                if not re.fullmatch(r"\+?[0-9]{3,20}", number):
                    raise Unavailable("Проверьте номер телефона")
                path = str(self.phone.invoke(modem, GATEWAY, "Dial", number))
                call_id = self.identities.setdefault(path, uuid.uuid4().hex)
                return {"id": call_id}
            path, state, _ = calls.get(call_id, ("", "", ""))
            if action == "answer" and state == "incoming":
                self.phone.invoke(path, CALL, "Answer")
            elif action == "hangup" and state in ("incoming", "waiting", "active", "dialing", "alerting", "held"):
                self.phone.invoke(path, CALL, "Hangup")
            else:
                raise Unavailable("Состояние звонка уже изменилось")
            return {}

    def active(self, call_id):
        with self.lock:
            _, calls = self.snapshot()
            return calls.get(call_id, ("", ""))[1] == "active"

    def audio_targets(self):
        if not self.capture or not self.playback:
            raise Unavailable("Настройте оба узла звука HFP")
        return json.loads(subprocess.check_output(["pw-dump"], timeout=3))

    def ready_audio(self, call_id):
        with self.lock:
            modem, calls = self.snapshot()
            if calls.get(call_id, ("", ""))[1] != "active":
                raise Unavailable("Звонок ещё не начат или уже завершён")
            transport = self.phone.invoke(modem, "org.freedesktop.DBus.Properties", "GetAll", TRANSPORT)
            if transport.get("State") == "idle" and transport.get("Codec"):
                self.phone.invoke(modem, TRANSPORT, "Activate")
        deadline = time.monotonic() + 4
        while True:
            nodes = [node.get("info", {}).get("props", {}) for node in self.audio_targets()
                     if node.get("type") == "PipeWire:Interface:Node"]
            endpoints = {(node.get("node.name"), node.get("media.class")) for node in nodes
                         if node.get("api.bluez5.profile") == "headset-audio-gateway"}
            if (self.capture, "Audio/Source") in endpoints and (self.playback, "Audio/Sink") in endpoints:
                return
            if time.monotonic() >= deadline or not self.active(call_id):
                raise Unavailable("Узлы звука HFP сейчас недоступны")
            time.sleep(0.2)

    def stream(self, connection, call_id, ready):
        if not self.media.acquire(blocking=False):
            raise Unavailable("Звук звонка уже подключён")
        processes = []
        try:
            self.ready_audio(call_id)
            common = ["--raw", "--rate", str(RATE), "--channels", "1", "--format", "s16", "--latency", "40ms",
                      "--properties", '{"node.dont-fallback":true,"node.dont-reconnect":true,"media.role":"Communication"}']
            recorder = subprocess.Popen(["pw-cat", "--record", "--target", self.capture, *common, "-"],
                                        stdout=subprocess.PIPE, stderr=subprocess.DEVNULL)
            processes.append(recorder)
            player = subprocess.Popen(["pw-cat", "--playback", "--target", self.playback, *common, "-"],
                                      stdin=subprocess.PIPE, stderr=subprocess.DEVNULL)
            processes.append(player)
            ready({"rate": RATE})
            self.relay(connection, recorder, player, call_id)
        finally:
            for process in processes:
                if process.poll() is None:
                    process.terminate()
                    try:
                        process.wait(timeout=1)
                    except subprocess.TimeoutExpired:
                        process.kill()
                        process.wait()
            self.media.release()

    def relay(self, connection, recorder, player, call_id):
        capture, playback = recorder.stdout.fileno(), player.stdin.fileno()
        for fd in (capture, playback):
            os.set_blocking(fd, False)
        connection.setblocking(False)
        to_phone, to_client = bytearray(), bytearray()
        check_at = time.monotonic() + 0.5
        while recorder.poll() is None and player.poll() is None:
            inputs, outputs = [], []
            if len(to_phone) < MAX_QUEUE:
                inputs.append(connection)
            if len(to_client) < MAX_QUEUE:
                inputs.append(capture)
            if to_phone:
                outputs.append(playback)
            if to_client:
                outputs.append(connection)
            readable, writable, _ = select.select(inputs, outputs, [], 0.25)
            if connection in readable:
                data = connection.recv(MAX_QUEUE - len(to_phone))
                if not data:
                    return
                to_phone.extend(data)
            if capture in readable:
                data = os.read(capture, MAX_QUEUE - len(to_client))
                if not data:
                    return
                to_client.extend(data)
            if playback in writable:
                del to_phone[:os.write(playback, to_phone)]
            if connection in writable:
                del to_client[:connection.send(to_client)]
            if time.monotonic() >= check_at:
                if not self.active(call_id):
                    return
                check_at = time.monotonic() + 0.5


class Handler(socketserver.StreamRequestHandler):
    rbufsize = 0

    def handle(self):
        self.request.settimeout(10)
        request = self.rfile.readline(2049)
        if not request.endswith(b"\n") or len(request) > 2048:
            return
        streaming = False

        def respond(values):
            self.wfile.write(json.dumps(values, ensure_ascii=False).encode() + b"\n")

        def ready(values):
            nonlocal streaming
            respond(values)
            streaming = True

        try:
            data = json.loads(request)
            action = data["action"]
            if action == "status":
                respond(self.server.bridge.status())
            elif action == "probe_audio":
                self.server.bridge.audio_targets()
                respond({})
            elif action in ("dial", "answer", "hangup"):
                respond(self.server.bridge.command(action, data.get("id", ""), data.get("number", "")))
            elif action == "audio":
                self.server.bridge.stream(self.request, data.get("id", ""), ready)
            else:
                raise Unavailable("Команда звонка неизвестна")
        except Exception as error:
            if not streaming:
                text = str(error) if isinstance(error, Unavailable) else "Сбой связи с PipeWire или Bluetooth"
                try:
                    respond({"error": text})
                except OSError:
                    pass


class Server(socketserver.ThreadingUnixStreamServer):
    daemon_threads = True


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--socket", required=True, type=Path)
    parser.add_argument("--device", required=True, help="путь сопряжённого телефона BlueZ")
    parser.add_argument("--capture", default="")
    parser.add_argument("--playback", default="")
    parser.add_argument("--reconnect", action="store_true", help="повторять подключение HFP к выбранному телефону")
    args = parser.parse_args()
    if not re.fullmatch(r"/org/bluez/hci\d+/dev_(?:[0-9A-F]{2}_){5}[0-9A-F]{2}", args.device):
        parser.error("нужен путь уже сопряжённого телефона BlueZ")
    address = args.device.rsplit("dev_", 1)[-1]
    for prefix, target in (("bluez_input", args.capture), ("bluez_output", args.playback)):
        if target and not re.fullmatch(rf"{prefix}\.(?:bluez_card\.)?{address}(?:\.[a-zA-Z0-9_]+)*", target, re.IGNORECASE):
            parser.error("укажите узлы BlueZ выбранного телефона")
    if os.path.lexists(args.socket):
        parser.error("путь сокета занят, проверьте запущенную службу")
    def stop(_signum, _frame):
        raise SystemExit()
    signal.signal(signal.SIGTERM, stop)
    os.umask(0o117)
    with Server(str(args.socket), Handler) as server:
        phone = PipeWire(args.device)
        server.bridge = Bridge(phone, args.capture, args.playback)
        if args.reconnect:
            threading.Thread(target=phone.reconnect, daemon=True).start()
        try:
            server.serve_forever()
        finally:
            args.socket.unlink(missing_ok=True)


if __name__ == "__main__":
    main()
