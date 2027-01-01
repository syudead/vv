import path from "node:path";

const runRoot = process.env.MDM_E2E_RUN_ROOT;
if (runRoot === undefined) throw new Error("MDM_E2E_RUN_ROOT is not configured");

export const serverBinary = path.join(
  runRoot,
  "bin",
  process.platform === "win32" ? "mdm.exe" : "mdm",
);

export const dataDir = path.join(runRoot, "data");
