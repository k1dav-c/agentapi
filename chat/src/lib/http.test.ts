import {describe, expect, test} from "bun:test";
import {getErrorMessage} from "./error-utils";
import {ApiError, call, jsonInit, refusal} from "./http";

const json = (body: unknown, status: number) => new Response(JSON.stringify(body), {status, headers: {"Content-Type": "application/json"}});
const words = {unanswered: "Nothing answered.", refused: (status: number) => `It answered ${status}.`};

describe("http", () => {
  test("a refusal says the hub's error, or huma's detail with its fields' errors", async () => {
    expect(await refusal(json({code: "not_found", message: "no such instance", error: "no such instance"}, 404))).toBe("no such instance");
    expect(await refusal(json({error: "older hub"}, 400))).toBe("older hub");
    expect(await refusal(json({title: "Unprocessable Entity", detail: "validation failed", errors: [{message: "expected string"}, {message: "too long"}]}, 422))).toBe(
      "validation failed: expected string, too long",
    );
    expect(await refusal(json({title: "Bad Gateway"}, 502))).toBe("Bad Gateway");
    expect(await refusal(new Response("Unauthorized", {status: 401}))).toBeUndefined();
    expect(await refusal(json(null, 500))).toBeUndefined();
  });

  test("call returns an ok answer and throws ApiError otherwise", async () => {
    const ok = await call(async () => json({}, 200), "/x", {}, words);
    expect(ok.status).toBe(200);
    const refused = await call(async () => new Response("", {status: 503}), "/x", {}, words).catch((error: unknown) => error);
    expect(refused).toBeInstanceOf(ApiError);
    expect(refused).toMatchObject({status: 503, message: "It answered 503."});
    const unanswered = await call(async () => Promise.reject(new TypeError("offline")), "/x", {}, words).catch((error: unknown) => error);
    expect(unanswered).toMatchObject({status: 0, message: "Nothing answered."});
  });

  test("a JSON request", () => {
    expect(jsonInit("PUT", {a: 1})).toEqual({method: "PUT", headers: {"Content-Type": "application/json"}, body: '{"a":1}'});
  });

  test("an error's words are its message", () => {
    expect(getErrorMessage(new ApiError("The hub didn't answer.", 0))).toBe("The hub didn't answer.");
  });
});
