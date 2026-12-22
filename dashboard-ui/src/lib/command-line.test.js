import { describe, expect, it } from "vitest";
import { extraRoutes, joinCommandLine } from "./command-line";

describe("joinCommandLine", () => {
  it("leaves plain words as they are", () => {
    expect(joinCommandLine(["--port", "8080"])).toBe("--port 8080");
  });
  it("quotes a word with a space or a quote", () => {
    expect(joinCommandLine(["--name", "hello world", "it's", ""])).toBe(`--name 'hello world' 'it'\\''s' ''`);
  });
});

describe("extraRoutes", () => {
  it("lists the routes beside the main host", () => {
    expect(extraRoutes({
      host: "web.example.com",
      rules: [{ host: "web.example.com", path: "/" }, { host: "www.example.com", path: "/" }, { host: "web.example.com", path: "/docs" }],
    })).toBe("www.example.com\nweb.example.com/docs");
  });
  it("is empty without rules", () => {
    expect(extraRoutes({ host: "web.example.com" })).toBe("");
  });
});
