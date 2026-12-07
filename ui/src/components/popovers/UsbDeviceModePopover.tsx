import { useCallback, useEffect, useState } from "react";
import { LuCheck, LuSettings, LuTriangleAlert } from "react-icons/lu";
import { useClose } from "@headlessui/react";

import { cx } from "@/cva.config";
import { JsonRpcResponse, useJsonRpc } from "@hooks/useJsonRpc";
import { useMouseStore } from "@hooks/stores";
import { useDeviceUiNavigation } from "@hooks/useAppNavigation";
import { m } from "@localizations/messages.js";
import { Button } from "@components/Button";
import { GridCard } from "@components/Card";
import LoadingSpinner from "@components/LoadingSpinner";
import { SettingsPageHeader } from "@components/SettingsPageheader";
import { UsbDeviceFixes, UsbDeviceSet, useUsbDeviceSwitch } from "@components/UsbDeviceFixes";
import type { UsbDeviceConfig } from "@components/UsbDeviceSetting";
import { findUsbPreset, usbPresetChange, usbPresets, type UsbPreset } from "@components/usbPresets";
import notifications from "@/notifications";

const optionClass = cx(
  "flex w-full items-center gap-x-2 rounded-sm px-2 py-1.5 text-left text-sm font-medium",
  "text-slate-700 dark:text-slate-200",
);

// The state of the USB device menu. The action bar holds it, so a switch that
// is still running, or the fixes it offers, are there again when the menu is
// opened again after it was closed.
export function useUsbDeviceMode() {
  const { send } = useJsonRpc();
  const mouseMode = useMouseStore(state => state.mouseMode);
  const [devices, setDevices] = useState<UsbDeviceConfig | null>(null);
  const [loadError, setLoadError] = useState<string | null>(null);
  const [requested, setRequested] = useState<string | null>(null);

  const load = useCallback(() => {
    setLoadError(null);
    send("getUsbDevices", {}, (resp: JsonRpcResponse) => {
      if ("error" in resp) {
        // A device set that may be stale must not decide what a preset does.
        setDevices(null);
        setLoadError(String(resp.error.data || resp.error.message || m.unknown_error()));
        return;
      }
      setDevices(resp.result as UsbDeviceConfig);
    });
  }, [send]);

  const onApplied = useCallback((set: UsbDeviceSet) => {
    setDevices(set);
    notifications.success(m.usb_device_updated());
  }, []);
  const usb = useUsbDeviceSwitch(onApplied);

  // Only the devices loaded here say which preset is on, so a preset the
  // device set already matches needs no request.
  const active = devices ? findUsbPreset(devices, false) : undefined;
  const choose = (preset: UsbPreset) => {
    if (!devices || usb.busy || preset === active) return;
    setRequested(preset.value);
    usb.request(usbPresetChange(preset, mouseMode));
  };

  return { devices, loadError, load, usb, active, requested, choose };
}

export type UsbDeviceMode = ReturnType<typeof useUsbDeviceMode>;

export default function UsbDeviceModePopover({ mode }: { mode: UsbDeviceMode }) {
  const { navigateTo } = useDeviceUiNavigation();
  const close = useClose();
  const { devices, loadError, load, usb, active, requested, choose } = mode;

  // Load the devices when the menu opens and again when a switch ends, also
  // one that failed, so the menu never marks a preset from an old device set.
  useEffect(() => {
    if (!usb.busy) load();
  }, [usb.busy, load]);

  return (
    <GridCard>
      <div className="space-y-4 p-4 py-3" data-testid="usb-device-mode-popover">
        <SettingsPageHeader
          title={m.action_bar_usb_devices()}
          description={m.usb_device_description()}
        />
        {loadError && !devices && (
          <div className="flex items-start gap-x-2" data-testid="usb-device-mode-load-error">
            <LuTriangleAlert className="mt-0.5 h-4 w-4 shrink-0 text-amber-600 dark:text-amber-400" />
            <div className="grow text-sm text-slate-700 dark:text-slate-300">
              {m.usb_device_failed_load({ error: loadError })}
            </div>
            <Button size="XS" theme="light" text={m.retry()} onClick={load} />
          </div>
        )}
        <div className="space-y-0.5">
          {usbPresets.map(preset => {
            const on = preset === active;
            return (
              <button
                key={preset.value}
                type="button"
                aria-pressed={on}
                disabled={!devices || usb.busy}
                data-testid={`usb-device-mode-option-${preset.value}`}
                className={cx(
                  optionClass,
                  "cursor-pointer hover:bg-blue-50 dark:hover:bg-slate-700",
                  "disabled:pointer-events-none",
                  on && "bg-blue-50 text-blue-700 dark:bg-slate-700 dark:text-blue-400",
                  (usb.busy || !devices) && "opacity-50",
                )}
                onClick={() => choose(preset)}
              >
                {usb.busy && requested === preset.value ? (
                  <LoadingSpinner className="h-4 w-4" />
                ) : (
                  <LuCheck className={cx("h-4 w-4 shrink-0", !on && "invisible")} />
                )}
                <span>{preset.label}</span>
              </button>
            );
          })}
          {devices && !active && (
            <div
              data-testid="usb-device-mode-option-custom"
              className={cx(
                optionClass,
                "bg-blue-50 text-blue-700 dark:bg-slate-700 dark:text-blue-400",
              )}
            >
              <LuCheck className="h-4 w-4 shrink-0" />
              <span>{m.usb_device_custom()}</span>
            </div>
          )}
        </div>
        <UsbDeviceFixes usb={usb} />
        <div className="flex justify-end">
          <Button
            size="XS"
            theme="light"
            text={m.settings_hardware()}
            LeadingIcon={LuSettings}
            data-testid="usb-device-mode-settings"
            onClick={() => {
              close();
              navigateTo("/settings/hardware");
            }}
          />
        </div>
      </div>
    </GridCard>
  );
}
