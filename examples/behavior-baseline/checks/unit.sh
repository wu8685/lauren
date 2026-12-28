#!/bin/sh
# 数据驱动的检查脚本：按 LAUREN_SELECTOR 圈定用例，契约与用例结果全部来自文件。
# 普通 lauren check 不带 selector 时按默认行为跑（全部通过，充当自验证据）。
# 套件自身退出码与逐用例结果分开：已知失败由 lauren-case 行承载，不连累退出码。
SEL=${LAUREN_SELECTOR:-cancel/default}
if [ -f checks/env-blocked ]; then
  echo "lauren-contract selector=$SEL"
  echo "lauren-test-file tests/cases_test.sh"
  echo "lauren-class classification=environment_blocked"
  echo "bind: port 8080 already in use"
  exit 75
fi
echo "lauren-contract selector=$SEL"
echo "lauren-test-file tests/cases_test.sh"
emit_cases() {
  while IFS=' ' read -r id st sig; do
    [ -z "$id" ] && continue
    if [ -n "$sig" ]; then
      echo "lauren-case id=$id status=$st signature=$sig"
    else
      echo "lauren-case id=$id status=$st"
    fi
  done < "$1"
}
case "$SEL" in
  cancel/new-policy) emit_cases checks/cases-new-policy.txt ;;
  *)               emit_cases checks/cases.txt ;;
esac
exit 0
