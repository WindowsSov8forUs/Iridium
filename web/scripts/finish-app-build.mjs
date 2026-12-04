import { renameSync, writeFileSync } from "node:fs";

const output = new URL("../../internal/desktop/assets/ui/", import.meta.url);
renameSync(new URL("app.html", output), new URL("index.html", output));
writeFileSync(new URL(".gitkeep", output), "");
