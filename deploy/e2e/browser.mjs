import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { chromium } from "playwright";

const base = "http://web";
const browser = await chromium.launch();
try {
    const page = await browser.newPage();
    page.setDefaultTimeout(15_000);

    const anonymous = await page.request.get(`${base}/api/log`);
    assert.equal(anonymous.status(), 401, "anonymous request to /api/log");
    await page.goto(base);
    assert.equal(new URL(page.url()).pathname, "/login/");
    await page.locator("#user-input").fill(process.env.KVMD_USER);
    await page.locator("#passwd-input").fill(process.env.KVMD_PASSWORD);
    await Promise.all([
        page.waitForURL(`${base}/`),
        page.locator("#login-button").click(),
    ]);

    const history = await page.request.get(`${base}/api/log`);
    assert.equal(history.status(), 200, "authenticated request to /api/log");
    assert.match(await history.text(), /kvmd\.service/);
    console.log("nginx login and /api/log authorization passed");

    let hidOnline = false;
    page.on("websocket", (ws) => {
        if (new URL(ws.url()).pathname === "/api/ws") {
            ws.on("framereceived", ({ payload }) => {
                if (typeof payload === "string") {
                    const message = JSON.parse(payload);
                    if (message.event_type === "hid" && message.event.online === true) {
                        hidOnline = true;
                    }
                }
            });
        }
    });
    await page.goto(`${base}/kvm/`, { waitUntil: "domcontentloaded" });

    // The dimensions and yellow/cyan bars distinguish the fixture from the
    // static placeholder and from a generated offline frame.
    await page.waitForFunction(() => {
        const image = document.querySelector("#stream-image");
        if (!image?.src.includes("/streamer/stream?") ||
            image.naturalWidth !== 320 || image.naturalHeight !== 240 ||
            !image.getClientRects().length) {
            return false;
        }
        const canvas = document.createElement("canvas");
        canvas.width = image.naturalWidth;
        canvas.height = image.naturalHeight;
        const ctx = canvas.getContext("2d");
        ctx.drawImage(image, 0, 0);
        const [yr, yg, yb] = ctx.getImageData(65, 20, 1, 1).data;
        const [cr, cg, cb] = ctx.getImageData(110, 20, 1, 1).data;
        return yr > 140 && yg > 140 && yb < 80 && cr < 80 && cg > 140 && cb > 140;
    });
    assert.ok(hidOnline, "online CH9329 state received through /api/ws");
    const streamer = await page.request.get(`${base}/api/streamer`);
    assert.equal(streamer.status(), 200);
    const { result: state } = await streamer.json();
    assert.equal(state.applied.resolution, "320x240");
    assert.equal(state.applied.desired_fps, state.params.desired_fps);
    console.log("KVM WebSocket and displayed MJPEG fixture passed");

    await page.locator("#stream-window").press("b");
    // Keep the browser session open while the VNC client checks both input
    // paths, so disconnect cleanup cannot stand in for the browser keyup.
    execFileSync("/e2e/vnc-live.test", [
        "-test.run", "^TestLiveComposeVideoAndInput$", "-test.v", "-test.timeout", "45s",
    ], { stdio: "inherit" });
} finally {
    await browser.close();
}
