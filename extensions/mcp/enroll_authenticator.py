"""Owner-run, local Windows enrollment. Never return the seed or OTP to MCP."""
import base64
import ctypes
import io
import json
from pathlib import Path
import secrets
import sys
import time
import tkinter as tk
from tkinter import ttk

from server import load_config
import approval
import remote_pc


def enroll(config):
    import segno
    dest = Path(config["state"]) / "authenticator.dpapi"
    if not remote_pc.enabled(config) or config["pc"].get("authenticator") is not True:
        raise ValueError("Remote approval is not enabled")
    if dest.exists():
        print("登録済みです。再登録の前に本人がローカルで失効させてください。")
        return
    secret = secrets.token_bytes(20)
    seed = base64.b32encode(secret).decode()
    uri = ("otpauth://totp/ai-org%20Remote:default?secret=" + seed +
           "&issuer=ai-org%20Remote&algorithm=SHA1&digits=6&period=30")
    buf = io.BytesIO()
    segno.make_qr(uri, error="m").save(buf, kind="png", scale=5, border=4)
    try:
        ctypes.windll.shcore.SetProcessDpiAwareness(1)
    except Exception:
        pass
    root = tk.Tk()
    root.title("ai-org Remote ｜ 本人の初回登録")
    root.configure(bg="#f4f6fa")
    box = tk.Frame(root, bg="white", padx=22, pady=14)
    box.pack(padx=12, pady=12, fill="both", expand=True)

    def label(text, size=10, color="#172b42"):
        item = tk.Label(box, text=text, font=("Yu Gothic UI",size), bg="white", fg=color)
        item.pack(pady=2)
        return item

    label("Google Authenticator を登録", 14)
    label("本人専用です。QR画像・確認コードは共有しないでください。", 10, "#8a4b00")
    label("① スマホの認証アプリで ＋ → QRコードをスキャン")
    image = tk.PhotoImage(data=base64.b64encode(buf.getvalue()).decode())
    tk.Label(box, image=image, bg="white").pack()
    label("② ai-org Remote の6桁をここに入力")
    code = ttk.Entry(box, show="*", width=12, justify="center", font=("Consolas",15))
    code.pack(pady=5)
    status = label("未登録　10分以内に登録してください。", 10, "#526579")
    started = time.monotonic()
    failures = 0

    def submit(event=None):
        nonlocal failures
        if code.instate(["disabled"]):
            return
        step = approval.match(secret, code.get(), time.time())
        code.delete(0, tk.END)
        if time.monotonic()-started >= 600 or failures >= 5:
            root.destroy()
            return
        if step < 0:
            failures += 1
            status.configure(text="コードを確認してください。残り%d回" % (5-failures), fg="#a1261b")
            if failures == 5:
                root.after(1500, root.destroy)
            return
        payload = json.dumps(dict(binding=remote_pc.binding(config), seed=seed, step=step)).encode()
        encrypted = approval.protect(payload)
        with dest.open("xb") as f:
            f.write(encrypted)
        for w in box.winfo_children():
            w.destroy()
        label("登録が完了しました", 14, "#1d6b3a")
        label("次の6桁から使えます。ウィンドウを閉じてください。")
        root.unbind("<Return>")
        ttk.Button(box,text="閉じる",command=root.destroy).pack(pady=8)

    tk.Button(box,text="この認証アプリを登録する",bg="#0b5cad",fg="white",
              font=("Yu Gothic UI",11,"bold"),command=submit).pack(fill="x",pady=6)
    root.bind("<Return>",submit)
    root.bind("<Escape>",lambda e: root.destroy())
    root.after(600000, root.destroy)
    code.focus_set()
    root.mainloop()


if __name__ == "__main__":
    enroll(load_config(sys.argv[1]))
