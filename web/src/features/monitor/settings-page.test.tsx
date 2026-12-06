import { describe, expect, it } from "vitest";

import { SettingsPage as CompatSettingsPage } from "./settings-page";
import { SettingsPage as FeatureSettingsPage } from "../settings/settings-page";

describe("monitor/settings-page 兼容导出", () => {
  it("保持向后兼容导出至独立 settings 模块", () => {
    expect(CompatSettingsPage).toBe(FeatureSettingsPage);
  });
});
