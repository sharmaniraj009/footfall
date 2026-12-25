import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";

// In development the Go server runs on :8090 and Vite passes API requests on to it.
export default defineConfig({
  plugins: [react()],
  server: { port: 5174, proxy: { "/api": "http://localhost:8090" } },
});
