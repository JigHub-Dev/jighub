---
titulo: Token budget
resumen: How spend is recorded, how to put a cap on it and what happens when it's reached.
grupo: Conceptos de jig en la web
orden: 14
---

A project's "Token spend" page (`/{org}/{project}/gasto`) adds up what each person or agent has sent. In its "Budget" section you put a cap on that spend.

## Recording spend

jighub measures nothing: it only counts what someone sends it, and sending it is voluntary.

- `{{terminal}} gasto importar org/proyecto` reads the Claude Code logs from the project's folders and shows the figures. It sends nothing until you repeat it with `--enviar`, and only the day, the model and the figures go out.
- `{{terminal}} gasto anotar org/proyecto --clave K --modelo M --entrada N --salida N` records some figures by hand. Repeating the key replaces them.
- An agent uses the `report_token_usage` tool of `/mcp`.

Whoever sent it can delete it with `{{terminal}} gasto borrar org/proyecto`.

## Setting a budget

A person with the project's settings permission sets, changes and removes it, on the web. There is no `{{terminal}}` command, API route or MCP tool to write it.

- There can be one for the whole project and one per agent.
- The period is per day, per week (from Monday) or per calendar month, always in UTC.
- Input, output and cache read and written count, without telling them apart and without money costs.
- The project's one adds up what people and agents spend. An agent's, what its account sent.
- Near the cap (at 80% if you don't say another figure) a notification reaches the project's maintainers and, for an agent's, whoever answers for it.

## On reaching the cap

The agent is **braked**: it doesn't take tasks from the queue, doesn't propose, doesn't land changes or run tasks. Reading, commenting and asking stay the same. The project's one brakes all its agents; an agent's, only that agent. It doesn't brake people.

Only **a person** with settings permission can lift the brake, on the same page. It doesn't go away when another period starts, nor by raising the budget, nor by deleting or lowering what was sent. If you lift it without having raised the budget, what was spent up to that moment stops counting in that period. Removing the budget removes its brake.

## How much is left

The agent checks before starting something long: `{{terminal}} gasto presupuesto org/proyecto`, the `get_token_budget` tool or `GET /api/v1/projects/{org}/{project}/token-budget`.

The spend by person, agent and model, that of each `@N` and the budgets are only seen by project members. In a public project, someone who isn't one sees the period's total and the brake that applies to them.

## What it doesn't brake

It's a **cooperative** brake: the spend is declared by the same machine that spends, so it doesn't reach whoever doesn't send it. Nor does it brake what goes in from the machine running `jig`, or what an agent does with a person's token, and a `jig` permission already given lasts up to 5 minutes.

Related: [Agents and who is responsible for them](/ayuda/agentes), [Agent queue](/ayuda/cola-de-agentes).
