// Account: register, verify, onboarding (workspace + forwarding mailbox),
// log out, log in, refresh rotation on reload, TOTP setup and MFA login. Beside it:
// signing up with an emailed code, logging in with the emailed link, and a new person
// signing up through the link their AI agent gave them, then approving it.

import { PASSWORD, api, assert, cfg, mailCode, mailLink, newPage, shot, totp, uid, until } from "../lib.mjs";

/** Opens the password form. The page starts there when a password was the last way in here. */
async function withPassword(page) {
  const field = page.getByRole("textbox", { name: "Password" });
  const byEmail = page.getByRole("button", { name: /continue with email/i });
  await field.or(byEmail).first().waitFor();
  if (await field.isVisible()) return;
  await byEmail.click();
  await page.getByRole("button", { name: "Use a password instead" }).click();
}

/** Asks for a sign-in email, from the login or the sign-up page. */
async function askForCode(page, path, email) {
  await page.goto(cfg.app + path);
  await page.getByRole("button", { name: /continue with email/i }).click();
  await page.getByLabel("Email").fill(email);
  await page.getByRole("button", { name: "Continue", exact: true }).click();
  await page.getByText("Check your email").waitFor();
}

export async function register(page, { name, email }) {
  await page.goto(cfg.app + "/register");
  await withPassword(page);
  await page.getByLabel("Name").fill(name);
  await page.getByLabel("Work email").fill(email);
  await page.getByRole("textbox", { name: "Password" }).fill(PASSWORD);
  await page.getByRole("button", { name: /create account/i }).click();
  await page.waitForURL(/\/onboarding/);
  await page.goto(await mailLink("/verify", email));
  await page.getByText("Email verified").waitFor();
}

export async function login(page, email, password = PASSWORD) {
  await page.goto(cfg.app + "/login");
  await withPassword(page);
  await page.getByLabel("Email").fill(email);
  await page.getByRole("textbox", { name: "Password" }).fill(password);
  await page.getByRole("button", { name: /^log in$/i }).click();
}

export async function logout(page) {
  await page.getByRole("button", { name: "Account menu" }).click();
  await page.getByRole("menuitem", { name: "Log out", exact: true }).click();
  await page.waitForURL(/\/login/);
}

/** The access token the app holds in memory, read through a fresh refresh. */
export async function accessToken(page) {
  return page.evaluate(async (api) => {
    const r = await fetch(api + "/v1/auth/refresh", { method: "POST", credentials: "include" });
    return r.ok ? (await r.json()).access_token : null;
  }, cfg.api);
}

export async function run(t) {
  const { page, problems, ctx } = await newPage("owner");
  t.problems.push(problems);
  const email = `owner-${uid()}@example.com`;
  t.owner = { email, name: "Ada Owner", page, ctx };

  await t.step("register and verify email", async () => {
    await register(page, { name: "Ada Owner", email });
  });

  await t.step("onboarding: create workspace", async () => {
    await page.goto(cfg.app + "/onboarding");
    await page.getByLabel("Workspace name").fill(`Acme ${uid()}`);
    await page.getByRole("button", { name: /create workspace|continue/i }).click();
    await page.waitForURL(/\/onboarding\/(products|mailbox)/);
  });

  await t.step("onboarding: a help desk and a shared inbox", async () => {
    // Asked only where the instance offers Mail; Both is the default and keeps every product on.
    if (!/\/onboarding\/products/.test(page.url())) return;
    assert(await page.getByRole("radio", { name: /^both/i }).isChecked(), "Both is the default");
    await page.getByRole("button", { name: "Continue", exact: true }).click();
    await page.waitForURL(/\/onboarding\/mailbox/);
  });

  await t.step("onboarding: forwarding mailbox", async () => {
    const support = `support-${uid()}@acme.test`;
    await page.getByLabel("Name", { exact: true }).fill("Support");
    await page.getByLabel("Email address").fill(support);
    await page.keyboard.press("Tab"); // commit the address so host detection runs
    await page.getByRole("radio", { name: /forward mail to opendesk/i }).click();
    await page.getByRole("button", { name: "Continue", exact: true }).click();
    await page.getByRole("button", { name: "Create mailbox" }).click();
    const addr = await until(async () => {
      const v = await page.locator("input[readonly], .mono").filter({ hasText: /@/ }).allInnerTexts();
      const inputs = await page.locator("input[readonly]").evaluateAll((els) => els.map((e) => e.value));
      return [...v, ...inputs].find((x) => x.includes("@in.") || x.includes("in.localhost"));
    }, "forwarding address shown");
    t.forwarding = addr.trim();
    t.supportEmail = support;
    await shot(page, "account-mailbox");
  });

  await t.step("finish onboarding to the inbox", async () => {
    await page.getByRole("button", { name: "Done", exact: true }).click();
    await page.waitForURL(/\/inbox\//);
    t.workspaceId = await page.evaluate(() => {
      for (let i = 0; i < localStorage.length; i++) {
        const k = localStorage.key(i);
        if (k?.startsWith("od-ws:")) return localStorage.getItem(k);
      }
      return null;
    });
    assert(t.workspaceId, "workspace remembered");
  });

  await t.step("log out and log in", async () => {
    await logout(page);
    await login(page, email);
    await page.waitForURL(/\/inbox\//);
  });

  await t.step("reload keeps the session (refresh rotation)", async () => {
    // One refresh cookie per signed-in account: od_rt_<user id hex>.
    const before = (await ctx.cookies()).find((c) => c.name.startsWith("od_rt_"))?.value;
    await page.reload();
    await page.waitForURL(/\/inbox\//);
    await page.getByRole("button", { name: "Account menu" }).waitFor();
    const after = (await ctx.cookies()).find((c) => c.name.startsWith("od_rt_"))?.value;
    assert(before && after && before !== after, "refresh cookie rotated");
    t.ownerToken = await accessToken(page);
  });

  await t.step("sign up with an emailed code, log in with the emailed link", async () => {
    const { page: other, ctx: otherCtx, problems: otherProblems } = await newPage("email sign-in");
    t.problems.push(otherProblems);
    const address = `code-${uid()}@example.com`;
    await askForCode(other, "/register", address);
    const used = await mailLink("/auth/email#", address);
    await other.getByLabel("6-digit code").fill(await mailCode(address));
    await other.getByLabel("Name").fill("Cleo Code");
    await other.getByRole("button", { name: /create account/i }).click();
    await other.waitForURL(/\/onboarding/);

    await otherCtx.clearCookies();
    await askForCode(other, "/login", address);
    const link = await until(async () => {
      const newest = await mailLink("/auth/email#", address);
      return newest !== used && newest;
    }, "a second sign-in email");
    await other.goto(link);
    await other.waitForURL(/\/onboarding/);
    assert(await accessToken(other), "signed in with the link");
    await otherCtx.close();
  });

  await t.step("a new person signs up through their agent's link and approves it", async () => {
    const address = `agent-setup-${uid()}@example.com`;
    const guide = await api("GET", "/auth.md");
    assert(guide.status === 200 && guide.text.includes("/v1/auth/agent/start"), "the guide for agents is served");
    const started = await api("POST", "/v1/auth/agent/start", { body: { client_name: "E2E agent", workspace_name: "Agent made" } });
    assert(started.status === 200, `start answered ${started.status}`);

    const { page: person, ctx: personCtx, problems: personProblems } = await newPage("agent approval");
    t.problems.push(personProblems);
    await person.goto(`${cfg.app}/connect?code=${started.json.user_code}`);
    await person.getByRole("link", { name: /create an account/i }).click();
    await person.getByRole("button", { name: /continue with email/i }).click();
    await person.getByLabel("Email").fill(address);
    await person.getByRole("button", { name: "Continue", exact: true }).click();
    await person.getByLabel("6-digit code").fill(await mailCode(address));
    await person.getByLabel("Name").fill("Avery Agent");
    await person.getByRole("button", { name: /create account/i }).click();
    await person.waitForURL(/\/connect\?code=/);
    const workspace = person.getByLabel("Workspace name");
    await workspace.waitFor();
    assert((await workspace.inputValue()) === "Agent made", "the agent's workspace name is filled in");
    await person.getByRole("button", { name: "Continue", exact: true }).click();
    await person.getByText(started.json.user_code).waitFor();
    await person.getByRole("button", { name: "Approve", exact: true }).click();
    await person.getByText("E2E agent is connected").waitFor();
    await personCtx.close();

    const done = await api("POST", "/v1/auth/agent/poll", { body: { device_code: started.json.device_code } });
    assert(done.status === 200 && done.json.api_key, `poll answered ${done.status}`);
    const ws = await api("GET", "/v1/workspace", { token: done.json.api_key });
    assert(ws.status === 200 && ws.json.name === "Agent made", `the key reads its workspace: ${ws.status}`);
  });

  if (process.env.E2E_SKIP_MFA === "1") return;

  await t.step("TOTP setup", async () => {
    await page.goto(cfg.app + "/settings/security");
    await page.getByRole("button", { name: "Set up" }).click();
    const dialog = page.getByRole("dialog");
    const secret = await until(async () => {
      const txt = await dialog.innerText();
      const m = txt.replace(/\s/g, "").match(/[A-Z2-7]{16,}/);
      return m?.[0];
    }, "totp secret shown");
    t.totpSecret = secret;
    await dialog.getByRole("button", { name: "Continue" }).click();
    await dialog.getByLabel("6-digit code").fill(await totp(secret));
    t.totpStep = Math.floor(Date.now() / 30_000);
    await dialog.getByRole("button", { name: "Verify" }).click();
    await dialog.getByText(/recovery/i).first().waitFor();
    // Mark the codes saved (copy or download), then finish.
    await dialog.getByRole("button", { name: /copy/i }).first().click().catch(() => {});
    const saved = dialog.getByRole("checkbox");
    if (await saved.count()) await saved.first().click();
    await dialog.getByRole("button", { name: "Done" }).click();
    await page.getByText("On", { exact: true }).first().waitFor();
  });

  await t.step("MFA login", async () => {
    await logout(page);
    await login(page, email);
    await page.getByLabel("6-digit code").waitFor();
    // The step used at setup is consumed (replay refused): wait for the next one.
    while (Math.floor(Date.now() / 30_000) <= t.totpStep) await page.waitForTimeout(500);
    t.totpStep = Math.floor(Date.now() / 30_000);
    await page.getByLabel("6-digit code").fill(await totp(t.totpSecret));
    const submit = page.getByRole("button", { name: /verify|continue|log in/i });
    if (await submit.isEnabled()) await submit.click().catch(() => {});
    await page.waitForURL(/\/inbox\//);
    t.ownerToken = await accessToken(page);
  });
}
