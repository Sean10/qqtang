"use strict";

function createModeEditor(container, starts) {
  const labels = ["包子", "比武", "英雄"];
  const cap = starts[starts.length - 1];
  const editors = labels.map((label, index) => {
    const column = document.createElement("div");
    column.className = "form-grid";
    const level = document.createElement("select");
    const score = document.createElement("input");
    const hint = document.createElement("span");
    level.id = "mode-level-" + index;
    score.id = "mode-score-" + index;
    Object.assign(score, { type: "number", min: 0, max: cap, step: 1, required: true });
    starts.forEach((start, i) => level.add(new Option(label + " · " + (i + 1) + " 级", i + 1)));
    for (const [title, control] of [[label + "等级", level], [label + "累计积分", score]]) {
      const field = document.createElement("label");
      field.className = "field";
      field.append(title, control);
      column.append(field);
    }
    hint.className = "field-help";
    column.append(hint);
    container.append(column);

    function show(total) {
      score.value = total;
      const i = starts.findLastIndex((minimum) => total >= minimum);
      level.value = i + 1;
      hint.textContent = i + 1 === starts.length ? "已满级" : "距下一级还需 " + (starts[i + 1] - total).toLocaleString() + " 分";
    }
    score.addEventListener("input", () => {
      if (score.validity.valid) show(score.valueAsNumber);
      else hint.textContent = "请输入 0 到 " + cap.toLocaleString() + " 的整数";
    });
    level.addEventListener("change", () => show(starts[Number(level.value) - 1]));
    return { show, score };
  });
  return {
    load: (values) => editors.forEach((editor, i) => editor.show(values[i])),
    values: () => editors.map(({ score }) => score.valueAsNumber),
  };
}
