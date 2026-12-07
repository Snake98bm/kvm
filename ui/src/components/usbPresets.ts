import type { MouseMode } from "@hooks/stores";
import { m } from "@localizations/messages.js";
import type { UsbDeviceConfig } from "@components/UsbDeviceSetting";

type MouseDevices = Pick<UsbDeviceConfig, "absolute_mouse" | "relative_mouse">;

// The devices a preset decides. A preset names the mouse as one device; the
// mouse mode in use picks which of the two mouse devices it turns on.
interface UsbPresetDevices {
  keyboard: boolean;
  mouse: boolean;
  mass_storage: boolean;
  audio: boolean;
}

export interface UsbPreset {
  value: string;
  label: string;
  devices: UsbPresetDevices;
}

export type UsbPresetChange = Pick<
  UsbDeviceConfig,
  "keyboard" | "absolute_mouse" | "relative_mouse" | "mass_storage" | "audio"
>;

export const usbPresets: UsbPreset[] = [
  {
    value: "keyboard_only",
    label: m.usb_device_keyboard_only(),
    devices: { keyboard: true, mouse: false, mass_storage: false, audio: false },
  },
  {
    value: "keyboard_mouse",
    label: m.usb_device_keyboard_and_mouse(),
    devices: { keyboard: true, mouse: true, mass_storage: false, audio: false },
  },
  {
    value: "keyboard_mouse_storage",
    label: m.usb_device_keyboard_mouse_and_mass_storage(),
    devices: { keyboard: true, mouse: true, mass_storage: true, audio: false },
  },
  {
    value: "default",
    label: m.usb_device_keyboard_mouse_mass_storage_and_audio(),
    devices: { keyboard: true, mouse: true, mass_storage: true, audio: true },
  },
];

export const mouseOn = (devices: MouseDevices) => devices.absolute_mouse || devices.relative_mouse;

export const withMouse = <T extends MouseDevices>(devices: T, on: boolean, mode: MouseMode): T => ({
  ...devices,
  absolute_mouse: on && mode === "absolute",
  relative_mouse: on && mode === "relative",
});

// The devices a preset sets. Devices it does not name stay as they are.
export function usbPresetChange(preset: UsbPreset, mode: MouseMode): UsbPresetChange {
  const { mouse, ...devices } = preset.devices;
  return withMouse({ ...devices, absolute_mouse: false, relative_mouse: false }, mouse, mode);
}

// The whole device set of a preset: every device it does not name is off.
export function usbPresetConfig(preset: UsbPreset, mode: MouseMode): UsbDeviceConfig {
  return {
    serial_console: false,
    camera: false,
    microphone: false,
    ...usbPresetChange(preset, mode),
  };
}

// The preset the device set matches. With exact, the devices no preset names
// must be off as well.
export function findUsbPreset(devices: UsbDeviceConfig, exact: boolean) {
  if (exact && (devices.serial_console || devices.camera || devices.microphone)) return undefined;
  return usbPresets.find(
    ({ devices: preset }) =>
      preset.keyboard === devices.keyboard &&
      preset.mouse === mouseOn(devices) &&
      preset.mass_storage === devices.mass_storage &&
      preset.audio === devices.audio,
  );
}
