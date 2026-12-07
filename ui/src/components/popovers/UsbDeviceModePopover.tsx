import { useCallback, useEffect, useState } from "react";
import { LuCheck, LuSettings } from "react-icons/lu";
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

export default function UsbDeviceModePopover() {
  const { send } = useJsonRpc();
  const { navigateTo } = useDeviceUiNavigation();
  const close = useClose();
  const mouseMode = useMouseStore(state => state.mouseMode);
  const [devices, setDevices] = useState<UsbDeviceConfig | null>(null);
  const [requested, setRequested] = useState<string | null>(null);

  const load = useCallback(() => {
    send("getUsbDevices", {}, (resp: JsonRpcResponse) => {
      if ("error" in resp) {
        notifications.error(
          m.usb_device_failed_load({ error: String(resp.error.data || m.unknown_error()) }),
        );
        return;
      }
      setDevices(resp.result as UsbDeviceConfig);
    });
  }, [send]);

  useEffect(() => {
    load();
  }, [load]);

  const onApplied = useCallback((set: UsbDeviceSet) => {
    setDevices(set);
    notifications.success(m.usb_device_updated());
  }, []);
  const usb = useUsbDeviceSwitch(onApplied);

  // Only the devices loaded here say which preset is on, so a preset the
  // device set already matches needs no request.
  const active = devices ? findUsbPreset(devices, false) : undefined;
  const choose = (preset: UsbPreset) => {
    if (preset === active) return;
    setRequested(preset.value);
    usb.request(usbPresetChange(preset, mouseMode));
  };

  return (
    <GridCard>
      <div className="space-y-4 p-4 py-3" data-testid="usb-device-mode-popover">
        <SettingsPageHeader
          title={m.action_bar_usb_devices()}
          description={m.usb_device_description()}
        />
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
                  usb.busy && "opacity-50",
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
