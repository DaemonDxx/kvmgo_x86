import assert from "node:assert/strict";
import { chromium } from "playwright";

const base = process.env.PIKVMGO_H264_BASE || "http://localhost";
const user = process.env.KVMD_USER || "admin";
const password = process.env.KVMD_PASSWORD;

assert.ok(password, "KVMD_PASSWORD is required");

// The bundled Playwright Chromium has VideoDecoder but no H.264 codecs. The
// KVM page should notice that and switch to MJPEG instead of reconnecting.
const browser = await chromium.launch();
try {
    const page = await browser.newPage();
    page.setDefaultTimeout(30_000);
    page.on("pageerror", (error) => console.log("page error:", error.message));

    await page.goto(base);
    assert.equal(new URL(page.url()).pathname, "/login/");
    await page.locator("#user-input").fill(user);
    await page.locator("#passwd-input").fill(password);
    await Promise.all([
        page.waitForURL(base + "/"),
        page.locator("#login-button").click(),
    ]);

    await page.goto(base + "/kvm/");
    await page.waitForFunction(() => document.querySelector("#stream-mode-radio-media")?.checked);
    await page.waitForFunction(
        () => document.querySelector("#stream-mode-radio-mjpeg")?.checked,
        null,
        {"timeout": 15_000},
    );
    await page.waitForFunction(() => {
        const image = document.querySelector("#stream-image");
        return image?.naturalWidth > 0 && image.getClientRects().length > 0;
    });

    assert.ok(
        await page.locator("#stream-mode-radio-mjpeg").isChecked(),
        "the KVM page did not fall back to MJPEG",
    );
    console.log("Chromium without H.264 fell back to MJPEG");
} finally {
    await browser.close();
}
