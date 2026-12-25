// The cost by model card of the Sessions page (spec 070). The server prices every call;
// this only words the amounts, through cost.js.
import { LABEL, totalCost } from "./cost.js";
import { el, plural } from "./fmt.js";
import { cardTable, createRangeCard } from "./tools-card.js";

const COLUMNS = [["Model", "name"], ["Calls", "num w-calls"], ["Main agent", "num w-cost"], ["Subagents", "num w-cost"], ["Total", "num w-cost"]];

// costCell is one amount; its hover names the calls behind it and what was left out.
function costCell(cell) {
  const c = totalCost(cell.cost);
  return [c.text, "num", `${plural(cell.calls, "call")}\n${c.title}`];
}

const row = (name, split) => [[name, "name", name], [String(split.total.calls), "num"], costCell(split.main), costCell(split.subagents), costCell(split.total)];

// costRows are the cells of the table: the models in the server's order, then all of them.
export function costRows(data) {
  return [...(data.items || []).map((m) => row(m.model, m)), row("All models", data.total)];
}

// HEADERS_ONLY says what the split cannot tell: it reads each call's agent id, nothing more.
export const HEADERS_ONLY = "Subagent calls captured without an agent id count as main agent.";

// noPriceText names the models left out of the amounts for want of a price, "" when none.
export function noPriceText(data) {
  const models = (data.total && data.total.total.cost.no_price_models) || [];
  return models.length ? `No price for ${models.join(", ")}: not in the amounts.` : "";
}

// createCostsCard builds the card; load(range) reads it for "today", "7d" or "30d".
export function createCostsCard(getJSON) {
  return createRangeCard({
    cls: "sp-costs",
    title: `Cost by model (${LABEL})`,
    path: "costs",
    getJSON,
    draw: (data) => ((data.items || []).length ? [cardTable(COLUMNS, costRows(data))] : [el("p", "muted", "No model calls in this range.")]),
    note: (data) => [noPriceText(data), (data.items || []).length ? HEADERS_ONLY : ""].filter(Boolean).join(" "),
  });
}
