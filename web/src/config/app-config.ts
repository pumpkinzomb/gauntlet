import { t } from "@/i18n";

import packageJson from "../../package.json";

const currentYear = new Date().getFullYear();

export const APP_CONFIG = {
  name: "GAUNTLET",
  version: packageJson.version,
  copyright: `© ${currentYear}, GAUNTLET.`,
  meta: {
    title: t("GAUNTLET — Autonomous Penetration Testing Console"),
    description: t("Console for the LLM-driven autonomous penetration testing system"),
  },
};
