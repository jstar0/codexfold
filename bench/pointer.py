"""pointer.py SOCKET X Y BUTTON: the pointer of the machine goes there and clicks."""
import json, socket, sys, time
path, x, y, button = sys.argv[1], int(sys.argv[2]), int(sys.argv[3]), sys.argv[4]
s = socket.socket(socket.AF_UNIX); s.connect(path); f = s.makefile("rw")
f.readline()
def call(name, **arguments):
    f.write(json.dumps({"execute": name, "arguments": arguments}) + "\n"); f.flush()
    while True:
        answer = json.loads(f.readline())
        if "event" not in answer:
            print(answer) if "error" in answer else None
            return answer
call("qmp_capabilities")
def move(x, y):
    call("input-send-event", events=[{"type": "abs", "data": {"axis": a, "value": v}} for a, v in (("x", x * 32767 // 1280), ("y", y * 32767 // 800))])
move(x - 40, y - 40); time.sleep(0.3); move(x, y); time.sleep(0.8)
for down in (True, False):
    call("input-send-event", events=[{"type": "btn", "data": {"down": down, "button": button}}]); time.sleep(0.1)
