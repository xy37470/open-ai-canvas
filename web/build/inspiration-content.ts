import type { Plugin } from "vite";
import { loadInspirationFiles } from "../scripts/inspiration-content.mjs";

type InspirationFiles = Record<string, Uint8Array>;

/**
 * 灵感内容有两条供给路径：随仓库提交的 web/public/inspirations 静态目录，
 * 以及按锁文件校验的内容包（离线安装或 Release 下载）。内容包可用时覆盖同名静态文件，
 * 拿不到就退回 public 目录；两者 URL 相同，前台不需要区分。
 */
async function loadContentPack(webDir: string, warn: (message: string) => void): Promise<InspirationFiles | null> {
    try {
        return (await loadInspirationFiles(webDir)) as InspirationFiles;
    } catch (error) {
        warn(`灵感内容包不可用，改用 web/public 静态灵感目录：${error instanceof Error ? error.message : String(error)}`);
        return null;
    }
}

export function inspirationContent(webDir: string): Plugin {
    return {
        name: "canvas-inspiration-content",
        async configureServer(server) {
            const files = await loadContentPack(webDir, (message) => server.config.logger.warn(message));
            if (!files) return;
            server.middlewares.use((request, response, next) => {
                const path = (request.url ?? "").split("?", 1)[0];
                if (!/^\/(?:inspirations|inspiration-thumbs)\/.+/.test(path)) return next();
                const name = path.slice(1);
                // 内容包没有的文件交给 public 静态目录兜底。
                if (!Object.hasOwn(files, name)) return next();
                if (request.method !== "HEAD" && request.method !== "GET") {
                    response.statusCode = 405;
                    response.setHeader("Allow", "GET, HEAD");
                    return response.end();
                }
                const bytes = files[name];
                response.setHeader("Content-Type", name.endsWith(".webp") ? "image/webp" : name.endsWith(".json") ? "application/json; charset=utf-8" : "text/plain; charset=utf-8");
                response.setHeader("Cache-Control", "no-cache");
                response.setHeader("Content-Length", bytes.byteLength);
                response.end(request.method === "HEAD" ? undefined : bytes);
            });
        },
        async generateBundle() {
            if (process.env.CANVAS_PACKAGED_INSPIRATIONS === "1") return;
            const files = await loadContentPack(webDir, (message) => this.warn(message));
            if (!files) return;
            for (const [fileName, source] of Object.entries(files)) this.emitFile({ type: "asset", fileName, source });
        },
    };
}
