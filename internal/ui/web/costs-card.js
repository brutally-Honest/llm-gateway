// The cost by model table of the Sessions page (spec 070). The server prices every call;
// this only words the amounts, through cost.js.
import { LABEL_LONG, totalCost } from "./cost.js";
import { num, plural } from "./fmt.js";
import { stateBox } from "./parts.js";
import { cardTable, createRangeCard, rangeLine, roomy } from "./tools-card.js";

// HEADERS_ONLY says what the split cannot tell: it reads each call's agent id, nothing more.
export const HEADERS_ONLY = "Subagent calls captured without an agent id count as main agent.";

const COLUMNS = [["Model", "name"], ["Calls", "r w-calls roomy"], ["Main agent", "r w-cost w-main roomy"], ["Subagents", "r w-cost", HEADERS_ONLY], ["Total", "r w-cost w-total"]];

// costCell is one amount; its hover names the calls behind it and what was left out.
function costCell(cell, cls = "r") {
  const c = totalCost(cell.cost);
  return [c.text, cls, `${plural(cell.calls, "call")}\n${c.title}`];
}

function row(name, split) {
  const main = costCell(split.main);
  const more = `${plural(split.total.calls, "call")} · main agent ${main[0]}`;
  const subs = costCell(split.subagents);
  return [[name, subs[0].length > 7 ? "name" : "name over", name, more], [num(split.total.calls), "r roomy"], roomy(main), subs, costCell(split.total, "r strong")];
}

// costRows are the cells of the table: the models in the server's order, then all of them.
export function costRows(data) {
  return [...(data.items || []).map((m) => row(m.model, m)), row("All models", data.total)];
}

// noPriceText names the models left out of the amounts for want of a price, "" when none.
const noPrice = (data) => (data.total && data.total.total.cost.no_price_models) || [];
export function noPriceText(data) {
  const models = noPrice(data);
  return models.length ? `No price for ${models.join(", ")}: not in the amounts.` : "";
}

// createCostsCard builds the part; load({ range, account, source }) reads it.
export function createCostsCard(getJSON, together) {
  return createRangeCard({
    cls: "sp-costs",
    title: "Cost by model",
    path: "costs",
    getJSON,
    together,
    words: (data, range) => rangeLine(plural((data.items || []).length, "model"), range, LABEL_LONG),
    draw: (data) => {
      if (!(data.items || []).length) return [stateBox({ title: "No model calls in this range." })];
      const rows = costRows(data);
      return [cardTable("Cost by model", COLUMNS, rows.slice(0, -1), rows[rows.length - 1])];
    },
    note: (data) => (noPrice(data).length ? [`no price for ${plural(noPrice(data).length, "model")}`, noPriceText(data)] : null),
  });
}
