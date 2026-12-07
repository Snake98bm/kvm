import { test, expect, type Page } from "@playwright/test";

import {
  callJsonRpc,
  ensureLocalAuthMode,
  skipWithoutCapability,
  skipWithoutRpc,
  waitForWebRTCReady,
} from "./helpers";

type Devices = Record<string, boolean>;

const origin = process.env.JETKVM_URL ? new URL(process.env.JETKVM_URL).origin : "";

const ALL: Devices = {
  keyboard: true,
  absolute_mouse: true,
  relative_mouse: false,
  mass_storage: true,
  serial_console: true,
  audio: true,
  camera: true,
  microphone: true,
};

test.use({
  channel: "chromium",
  launchOptions: { args: [`--unsafely-treat-insecure-origin-as-secure=${origin}`] },
});

test.describe.configure({ mode: "serial" });

async function open(page: Page, path: string) {
  await page.goto(path);
  await page.waitForLoadState("networkidle");
  await waitForWebRTCReady(page);
}

async function devices(page: Page) {
  return (await callJsonRpc(page, "getUsbDevices")) as Devices;
}

async function osServices(page: Page) {
  const settings = (await callJsonRpc(page, "getOsServicesSettings")) as { enabled: boolean };
  return settings.enabled;
}

async function withDevices(page: Page, set: Devices, run: () => Promise<void>) {
  await page.goto("/");
  await page.waitForLoadState("networkidle");
  await ensureLocalAuthMode(page, { mode: "noPassword" });
  await waitForWebRTCReady(page);
  await skipWithoutRpc(page, "checkUsbDevices", "USB device check");
  await skipWithoutCapability(page, "os_services");
  const original = { ...(await devices(page)), os_services: await osServices(page) };
  const audio = (await callJsonRpc(page, "getAudioConfig")) as { enabled: boolean };
  try {
    await callJsonRpc(page, "setUsbDevices", { devices: { ...set, os_services: false } }, 30_000);
    await run();
  } finally {
    await callJsonRpc(page, "setUsbDevices", { devices: original }, 30_000);
    await callJsonRpc(page, "setAudioConfig", { params: audio }, 30_000);
  }
}

test("the USB settings name the changes that make room for one more device", async ({ page }) => {
  test.setTimeout(120_000);
  const set = { ...ALL, audio: false, microphone: false, camera: false };
  await withDevices(page, set, async () => {
    await open(page, "/settings/hardware");
    const fixes = page.getByTestId("usb-device-fixes");
    await expect(fixes).toHaveCount(0);

    await page.getByTestId("usb-device-camera").check();
    await expect(fixes).toBeVisible();
    await expect(page.getByTestId("usb-device-update")).toBeDisabled();
    await expect(page.getByTestId("usb-device-fix-camera-off")).toHaveCount(0);
    expect((await devices(page)).camera).toBe(false);

    await page.getByTestId("usb-device-fix-mass_storage-off").click();
    await expect
      .poll(() => devices(page), { timeout: 30_000 })
      .toEqual({ ...set, camera: true, mass_storage: false });
    await expect(fixes).toHaveCount(0);
  });
});

test("the camera popover turns the USB camera on after the user picks a device to turn off", async ({
  page,
}) => {
  test.setTimeout(120_000);
  const set = { ...ALL, audio: false, microphone: false, camera: false };
  await withDevices(page, set, async () => {
    await open(page, "/");
    await page.getByTestId("action-bar-host-media").click();
    await expect(page.getByTestId("host-media-camera-status")).toHaveText("Off");
    await page.getByTestId("host-media-camera-turn-on").click();
    const fixes = page.getByTestId("usb-device-fixes");
    await expect(fixes).toBeVisible();
    expect((await devices(page)).camera).toBe(false);

    const mouseFix = page.getByTestId("usb-device-fix-absolute_mouse-off");
    await expect(mouseFix).toHaveText("Turn off");
    await expect(fixes.getByRole("listitem").filter({ has: mouseFix })).toContainText("Mouse");
    await expect(fixes.locator('[data-testid*="_mouse-on"]')).toHaveCount(0);

    const fix = page.getByTestId("usb-device-fix-mass_storage-off");
    await expect(fix).toHaveText("Turn off");
    await fix.click();
    await expect(page.getByTestId("host-media-camera-share")).toBeVisible({ timeout: 30_000 });
    expect(await devices(page)).toEqual({ ...set, camera: true, mass_storage: false });
  });
});

test("the microphone popover turns the USB microphone on at once when it fits", async ({
  page,
}) => {
  test.setTimeout(120_000);
  await withDevices(page, { ...ALL, microphone: false }, async () => {
    await open(page, "/");
    await page.getByTestId("action-bar-host-media").click();
    await page.getByTestId("host-media-microphone-turn-on").click();
    await expect(page.getByTestId("host-media-microphone-share")).toBeVisible({ timeout: 30_000 });
    await expect(page.getByTestId("usb-device-fixes")).toHaveCount(0);
    expect(await devices(page)).toEqual(ALL);
  });
});

test("the OS Services switch asks which USB device to turn off", async ({ page }) => {
  test.setTimeout(120_000);
  await withDevices(page, ALL, async () => {
    await open(page, "/settings/os-services");
    const toggle = page.getByTestId("os-services-enabled");
    await expect(toggle).not.toBeChecked();

    await toggle.click();
    await expect(page.getByTestId("usb-device-fixes")).toBeVisible();
    await expect(page.getByTestId("usb-device-fix-os_services-off")).toHaveCount(0);
    expect(await osServices(page)).toBe(false);

    await page.getByTestId("usb-device-fix-serial_console-off").click();
    await expect(toggle).toBeChecked({ timeout: 30_000 });
    expect(await osServices(page)).toBe(true);
    expect(await devices(page)).toEqual({ ...ALL, serial_console: false });
  });
});

test("the speaker popover turns USB audio on", async ({ page }) => {
  test.setTimeout(120_000);
  const set = { ...ALL, serial_console: false, camera: false, microphone: false, audio: false };
  await withDevices(page, set, async () => {
    await open(page, "/");
    await page.getByTestId("action-bar-host-media").click();
    await page.getByTestId("host-media-speaker-turn-on").click();
    await expect(page.getByTestId("host-media-speaker-status")).toHaveText("On", {
      timeout: 30_000,
    });
    expect(await devices(page)).toEqual({ ...set, audio: true });
  });
});

test("the USB settings turn the relative mouse on again after the mouse was off", async ({
  page,
}) => {
  test.setTimeout(120_000);
  const set = { ...ALL, absolute_mouse: false, relative_mouse: true };
  await withDevices(page, set, async () => {
    await open(page, "/settings/hardware");
    const mouse = page.getByTestId("usb-device-mouse");
    const update = page.getByTestId("usb-device-update");
    await expect(async () => {
      await mouse.uncheck();
      await update.click();
      expect(await devices(page)).toEqual({ ...set, relative_mouse: false });
    }).toPass({ timeout: 30_000 });
    await expect(async () => {
      await mouse.check();
      await update.click();
      expect(await devices(page)).toEqual(set);
    }).toPass({ timeout: 30_000 });
  });
});

test("the mouse settings switch the USB device set to the mouse of the chosen mode", async ({
  page,
}) => {
  test.setTimeout(120_000);
  await withDevices(page, ALL, async () => {
    await open(page, "/settings/mouse");
    const relative = page.getByTestId("mouse-mode-relative");
    const absolute = page.getByTestId("mouse-mode-absolute");

    await relative.click();
    await expect
      .poll(() => devices(page), { timeout: 30_000 })
      .toEqual({ ...ALL, absolute_mouse: false, relative_mouse: true });

    await expect(absolute).toBeEnabled({ timeout: 30_000 });
    await absolute.click();
    await expect.poll(() => devices(page), { timeout: 30_000 }).toEqual(ALL);
  });
});

test("the USB settings keep the relative mouse when they restore the default devices", async ({
  page,
}) => {
  test.setTimeout(120_000);
  const set = { ...ALL, absolute_mouse: false, relative_mouse: true };
  await withDevices(page, set, async () => {
    await open(page, "/settings/hardware");
    await page.getByTestId("usb-device-restore-default").click();
    await expect
      .poll(() => devices(page), { timeout: 30_000 })
      .toMatchObject({ absolute_mouse: false, relative_mouse: true, camera: false });
  });
});

test("the action bar USB menu switches presets and leaves the other USB devices alone", async ({
  page,
}) => {
  test.setTimeout(120_000);
  const set = { ...ALL, audio: false, camera: false, microphone: false };
  await withDevices(page, set, async () => {
    await open(page, "/");
    await page.locator('[data-testid="usb-device-mode-button"]:visible').click();
    const storage = page.getByTestId("usb-device-mode-option-keyboard_mouse_storage");
    const keyboardOnly = page.getByTestId("usb-device-mode-option-keyboard_only");
    await expect(storage).toHaveAttribute("aria-pressed", "true");
    await expect(page.getByTestId("usb-device-mode-option-custom")).toHaveCount(0);

    await keyboardOnly.click();
    await expect
      .poll(() => devices(page), { timeout: 30_000 })
      .toEqual({ ...set, absolute_mouse: false, mass_storage: false });
    await expect(keyboardOnly).toHaveAttribute("aria-pressed", "true", { timeout: 30_000 });
    await expect(storage).toHaveAttribute("aria-pressed", "false");
    await expect(page.getByTestId("usb-device-fixes")).toHaveCount(0);
  });
});

test("the action bar USB menu shows a custom device set and links to the hardware settings", async ({
  page,
}) => {
  test.setTimeout(120_000);
  const set = {
    ...ALL,
    mass_storage: false,
    serial_console: false,
    camera: false,
    microphone: false,
  };
  await withDevices(page, set, async () => {
    await open(page, "/");
    await page.locator('[data-testid="usb-device-mode-button"]:visible').click();
    await expect(page.getByTestId("usb-device-mode-option-custom")).toBeVisible();
    await expect(
      page.locator('[data-testid^="usb-device-mode-option-"][aria-pressed="true"]'),
    ).toHaveCount(0);

    await page.getByTestId("usb-device-mode-settings").click();
    await expect(page).toHaveURL(/\/settings\/hardware$/);
    await expect(page.getByTestId("usb-device-mode-popover")).toHaveCount(0);
  });
});

test("the mount menu offers to turn on USB storage while it is off", async ({ page }) => {
  test.setTimeout(120_000);
  const set = {
    ...ALL,
    mass_storage: false,
    serial_console: false,
    camera: false,
    microphone: false,
  };
  await withDevices(page, set, async () => {
    await open(page, "/");
    await expect(
      callJsonRpc(page, "mountWithStorage", { filename: "my-image.iso", mode: "CDROM" }),
    ).rejects.toThrow(/USB storage is turned off/);

    await page.getByRole("button", { name: "Virtual Media" }).click();
    const notice = page.getByTestId("mount-usb-storage-off");
    await expect(notice).toBeVisible();
    await expect(page.getByTestId("mount-add-new-media")).toBeDisabled();

    await page.getByTestId("mount-usb-storage-turn-on").click();
    await expect
      .poll(() => devices(page), { timeout: 30_000 })
      .toMatchObject({ mass_storage: true, serial_console: false, camera: false });
    await expect(notice).toHaveCount(0, { timeout: 30_000 });
    await expect(page.getByTestId("mount-add-new-media")).toBeEnabled();
  });
});
