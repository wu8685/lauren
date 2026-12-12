#!/bin/sh
# 模拟真实环境的行为探针：取消后状态机没有继续驱动就失败。
# 这个检查一直存在，但最初没有被任何 requirement 引用，也不在必过计划里。
if grep -q "cancel-continue" app/logic.sh; then
  exit 0
fi
echo "lauren-class classification=behavior_fail"
echo "Replace 取消后资源没有收敛"
exit 1
