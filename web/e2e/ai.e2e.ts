import type { Page } from "@playwright/test";
import { expect, given, test, then, when } from "./fixtures.ts";

const settings = (page: Page) => page.getByRole("region", { name: "AI answers" });
const answer = (page: Page) => page.getByRole("region", { name: "AI answer", exact: true });
const askAI = (page: Page) => page.getByRole("button", { name: "Ask AI", exact: true });
const followUp = (page: Page) => answer(page).getByRole("textbox", { name: "Ask a follow-up" });
const docResult = (page: Page) =>
  page.getByRole("link", { name: "axum - Rust - Docs.rs", exact: true });
const repoResult = (page: Page) => page.getByRole("link", { name: "tokio-rs/axum", exact: true });
const firstAnswer = "Axum is a Rust web framework";
const secondAnswer = "Tokio provides the async runtime";

async function openSettings(page: Page) {
  await page.goto("/");
  await page.getByRole("link", { name: "Settings", exact: true }).click();
}

async function enableAI(page: Page, endpoint: string) {
  const section = settings(page);
  await section.getByRole("textbox", { name: "Endpoint URL" }).fill(endpoint);
  await section.getByRole("button", { name: "Find models" }).click();
  await expect(section.getByText(/Connected: 1 models/)).toBeVisible();
  await section.getByRole("combobox", { name: "Model", exact: true }).click();
  await page.getByRole("option", { name: "stub-model", exact: true }).click();
  await section.getByRole("switch", { name: "Enable AI answers" }).click();
  await section.getByRole("button", { name: "Save", exact: true }).click();
  await expect(section.getByText("Saved", { exact: true })).toBeVisible();
}

async function search(page: Page, query: string) {
  await page.goto("/");
  const field = page.getByRole("combobox", { name: "Search" });
  await field.fill(query);
  await field.press("Enter");
}

async function sendFollowUp(page: Page, question: string) {
  await followUp(page).fill(question);
  await answer(page).getByRole("button", { name: "Send follow-up" }).click();
}

function watchAnswerRequests(page: Page) {
  const paths: string[] = [];
  page.on("request", (request) => {
    const path = new URL(request.url()).pathname;
    if (path === "/api/ai/answer" || path === "/api/ai/followup") paths.push(path);
  });
  return paths;
}

async function expectCitations(page: Page) {
  for (const [number, result] of [
    ["1", docResult(page)],
    ["2", repoResult(page)],
  ] as const) {
    await expect(answer(page).getByRole("link", { name: number, exact: true })).toHaveAttribute(
      "href",
      (await result.getAttribute("href"))!,
    );
  }
}

test("AI settings explain what is shared and save when answers are turned on or off", async ({
  page,
  stack,
}) => {
  const section = settings(page);
  const enabled = section.getByRole("switch", { name: "Enable AI answers" });
  await given("I open AI settings with AI answers off", async () => {
    await openSettings(page);
    await expect(enabled).toBeVisible();
    await expect(enabled).not.toBeChecked();
    await expect(
      section.getByText(
        /your question and the top results' titles, URLs and snippets are sent to the installation's configured AI service/,
      ),
    ).toBeVisible();
  });
  await when("I find the endpoint's model and enable AI answers", async () => {
    await enableAI(page, `${stack.stub}/v1`);
  });
  await then("the endpoint, model, and enabled switch persist after reload", async () => {
    await page.reload();
    await expect(enabled).toBeChecked();
    await expect(section.getByRole("textbox", { name: "Endpoint URL" })).toHaveValue(
      `${stack.stub}/v1`,
    );
    await expect(section.getByRole("combobox", { name: "Model", exact: true })).toHaveValue(
      "stub-model",
    );
  });
  await when("I turn AI answers off and save", async () => {
    await enabled.click();
    await section.getByRole("button", { name: "Save", exact: true }).click();
    await expect(section.getByText("Saved", { exact: true })).toBeVisible();
  });
  await then("a question returns search results with no AI answer or Ask AI control", async () => {
    const requests = watchAnswerRequests(page);
    await search(page, "What is Axum?");
    await expect(docResult(page)).toBeVisible();
    await expect(answer(page)).toHaveCount(0);
    await expect(askAI(page)).toHaveCount(0);
    expect(requests).toEqual([]);
  });
});

test("ordinary searches leave AI idle until I ask for a cited answer", async ({ page, stack }) => {
  const requests = watchAnswerRequests(page);
  await given("AI answers are enabled", async () => {
    await openSettings(page);
    await enableAI(page, `${stack.stub}/v1`);
  });
  await when("I search for ordinary keywords", async () => {
    await search(page, "rust axum");
  });
  await then("the results and Ask AI are available without starting an answer", async () => {
    await expect(docResult(page)).toBeVisible();
    await expect(askAI(page)).toBeVisible();
    await expect(answer(page)).toHaveCount(0);
    expect(requests).toEqual([]);
  });
  await when("I click Ask AI", async () => {
    await askAI(page).click();
  });
  await then("I get an answer whose numbered citations link to the matching results", async () => {
    await expect(answer(page).getByRole("status", { name: "", exact: true })).toHaveText(
      "AI answer ready.",
    );
    await expect(answer(page).getByText(firstAnswer)).toBeVisible();
    await expectCitations(page);
    expect(requests).toEqual(["/api/ai/answer"]);
  });
});

test("a question gets an automatic answer on the web tab and stays AI-free on Images", async ({
  page,
  stack,
}) => {
  const requests = watchAnswerRequests(page);
  await given("AI answers and automatic answers are enabled", async () => {
    await openSettings(page);
    await enableAI(page, `${stack.stub}/v1`);
    await expect(
      settings(page).getByRole("switch", { name: "Answer questions automatically" }),
    ).toBeChecked();
  });
  await when("I search for a question ending in a question mark", async () => {
    await search(page, "What is Axum?");
  });
  await then("AI answers the question alongside the web results", async () => {
    await expect(answer(page).getByRole("status", { name: "", exact: true })).toHaveText(
      "AI answer ready.",
    );
    await expect(answer(page).getByText(firstAnswer)).toBeVisible();
    await expect(docResult(page)).toBeVisible();
  });
  await when("I switch to Images for the same question", async () => {
    await page
      .getByRole("navigation", { name: "Search type" })
      .getByRole("link", { name: "Images", exact: true })
      .click();
  });
  await then("the image grid opens with no viewer or AI controls", async () => {
    const images = page.getByRole("list", { name: "Images" });
    await expect(images.getByRole("listitem").first()).toBeVisible();
    await expect(page.getByRole("dialog")).toHaveCount(0);
    await expect(askAI(page)).toHaveCount(0);
    await expect(answer(page)).toHaveCount(0);
    expect(requests).toEqual(["/api/ai/answer"]);
  });
});

test("I can ask a follow-up and read both answers in the same panel", async ({ page, stack }) => {
  await given("the first answer has finished", async () => {
    await openSettings(page);
    await enableAI(page, `${stack.stub}/v1`);
    await search(page, "What is Axum?");
    await expect(answer(page).getByRole("status", { name: "", exact: true })).toHaveText(
      "AI answer ready.",
    );
  });
  await when("I send a follow-up question", async () => {
    await sendFollowUp(page, "What does Tokio do?");
  });
  await then("the panel keeps the first answer and adds the new question and answer", async () => {
    const panel = answer(page);
    await expect(panel.getByRole("status", { name: "", exact: true })).toHaveText(
      "Follow-up answer ready.",
    );
    await expect(panel.getByText(firstAnswer)).toBeVisible();
    await expect(panel.getByText("What does Tokio do?", { exact: true })).toBeVisible();
    await expect(panel.getByText(secondAnswer)).toBeVisible();
    await expect(followUp(page)).toHaveValue("");
  });
});

test("I can stop a streaming answer and retry it", async ({ page, stack }) => {
  const panel = answer(page);
  const stop = panel.getByRole("button", { name: "Stop generating" });
  await given("the endpoint has streamed the first word and is holding the rest", async () => {
    await openSettings(page);
    await enableAI(page, `${stack.stub}/v1`);
    await search(page, "What is Axum zz-ai-stop?");
    await expect(panel.getByText("Axum", { exact: true })).toBeVisible();
    await expect(stop).toBeVisible();
    await expect(followUp(page)).toHaveCount(0);
  });
  await when("I stop the answer", async () => {
    await stop.click();
  });
  await then("the partial answer stays visible with a retry control", async () => {
    await expect(panel.getByText("Axum", { exact: true })).toBeVisible();
    await expect(panel.getByRole("alert")).toHaveText("Stopped.");
    await expect(stop).toHaveCount(0);
  });
  await when("I retry the answer", async () => {
    await panel.getByRole("button", { name: "Try again" }).click();
  });
  await then("the full answer arrives and I can ask a follow-up", async () => {
    await expect(panel.getByRole("status", { name: "", exact: true })).toHaveText(
      "AI answer ready.",
    );
    await expect(panel.getByText(firstAnswer)).toBeVisible();
    await expect(followUp(page)).toBeVisible();
  });
});

test("a failed follow-up explains the endpoint error and keeps the earlier answers", async ({
  page,
  stack,
}) => {
  const panel = answer(page);
  const retry = panel.getByRole("button", { name: "Try this follow-up again" });
  await given("the first answer and one follow-up succeeded", async () => {
    await openSettings(page);
    await enableAI(page, `${stack.stub}/v1`);
    await search(page, "What is Axum?");
    await sendFollowUp(page, "What does Tokio do?");
    await expect(panel.getByRole("status", { name: "", exact: true })).toHaveText(
      "Follow-up answer ready.",
    );
  });
  await when("I send a second follow-up and the endpoint fails", async () => {
    await sendFollowUp(page, "Can you elaborate zz-ai-error?");
  });
  await then(
    "the error offers a retry for the failed turn and preserves the earlier turns",
    async () => {
      await expect(panel.getByRole("alert")).toHaveText(
        "The AI endpoint reported an error while answering.",
      );
      await expect(retry).toBeVisible();
      await expect(panel.getByText(firstAnswer)).toBeVisible();
      await expect(panel.getByText("What does Tokio do?", { exact: true })).toBeVisible();
      await expect(panel.getByText(secondAnswer)).toBeVisible();
      await expect(
        panel.getByText("Can you elaborate zz-ai-error?", { exact: true }),
      ).toBeVisible();
      // Both the original answer and the successful follow-up cite the second result.
      const citations = panel.getByRole("link", { name: "2", exact: true });
      await expect(citations).toHaveCount(2);
      for (const citation of await citations.all()) {
        await expect(citation).toHaveAttribute(
          "href",
          (await repoResult(page).getAttribute("href"))!,
        );
      }
      await expect(panel.getByRole("link", { name: "Search for this instead" })).toHaveAttribute(
        "href",
        "/search?q=What+does+Tokio+do%3F&ai=1",
      );
    },
  );
  await when("I retry the failed follow-up", async () => {
    const response = page.waitForResponse(
      (response) => new URL(response.url()).pathname === "/api/ai/followup",
    );
    await retry.click();
    await response;
  });
  await then(
    "the error stays on that turn and the successful follow-up is still visible",
    async () => {
      await expect(panel.getByRole("alert")).toHaveText(
        "The AI endpoint reported an error while answering.",
      );
      await expect(panel.getByText(secondAnswer)).toBeVisible();
    },
  );
});
