import assert from "node:assert/strict";
import { chromium } from "playwright";

const base = process.env.PIKVMGO_H264_BASE || "http://localhost";
const user = process.env.KVMD_USER || "admin";
const password = process.env.KVMD_PASSWORD;

assert.ok(password, "KVMD_PASSWORD is required");

const browser = await chromium.launch({channel: "chrome"});
try {
    const page = await browser.newPage();
    page.setDefaultTimeout(30_000);
    page.on("pageerror", (error) => console.log("page error:", error.message));

    const profiles = new Set();
    page.on("websocket", (ws) => {
        if (new URL(ws.url()).pathname !== "/api/media/ws") {
            return;
        }
        ws.on("framereceived", ({payload}) => {
            if (typeof payload !== "string") {
                return;
            }
            const message = JSON.parse(payload);
            const profile = message.event?.video?.h264?.profile_level_id;
            if (message.event_type === "media" && profile) {
                profiles.add(profile);
            }
        });
    });

    await page.goto(base);
    assert.equal(new URL(page.url()).pathname, "/login/");
    await page.locator("#user-input").fill(user);
    await page.locator("#passwd-input").fill(password);
    await Promise.all([
        page.waitForURL(base + "/"),
        page.locator("#login-button").click(),
    ]);

    await page.goto(base + "/kvm/");
    const h264Supported = await page.evaluate(async () => {
        if (!isSecureContext || !window.VideoDecoder) {
            return false;
        }
        const support = await VideoDecoder.isConfigSupported({
            "codec": "avc1.42E01F",
            "optimizeForLatency": true,
        });
        return support.supported;
    });
    assert.ok(h264Supported, "Google Chrome cannot decode H.264; install a H.264-capable Chrome");

    const checkCanvas = async (width, height) => {
        await page.waitForFunction(([width, height]) => {
            const canvas = document.querySelector("#stream-canvas");
            return canvas?.width === width &&
                canvas?.height === height &&
                canvas.getClientRects().length > 0;
        }, [width, height]);
        assert.ok(
            await page.locator("#stream-mode-radio-media").isChecked(),
            "the KVM page did not select Direct H.264",
        );
        console.log(`Direct H.264 decoded ${width}x${height}`);
    };

    await checkCanvas(1920, 1080);
    for (const [width, height, bitrate] of [[1280, 720, 2000], [1920, 1080, 4000]]) {
        const response = await page.request.post(
            `${base}/api/streamer/set_params?resolution=${width}x${height}` +
            `&desired_fps=30&h264_bitrate=${bitrate}&h264_gop=30`,
        );
        assert.equal(response.status(), 200, "set_params failed");
        await checkCanvas(width, height);
    }

    assert.ok(
        profiles.size >= 2,
        `the browser received only one H.264 profile: ${[...profiles].join(", ")}`,
    );
    console.log("H.264 profiles from SPS:", [...profiles].join(", "));
} finally {
    await browser.close();
}
