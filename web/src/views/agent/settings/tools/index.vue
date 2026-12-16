<!-- 排查工具：ping / traceroute / tcpdump / netstat -->
<template>
  <div class="art-full-height">
    <div class="mb-3 flex items-center justify-between">
      <div>
        <h3 class="text-lg font-semibold">排查工具</h3>
        <p class="mt-1 text-sm text-gray-500">内置 ping、traceroute、tcpdump、netstat 命令，实时查看执行结果</p>
      </div>
    </div>

    <ElCard shadow="never">
      <ElTabs v-model="tool">
        <ElTabPane label="Ping" name="ping" />
        <ElTabPane label="Traceroute" name="traceroute" />
        <ElTabPane label="TCPDump" name="tcpdump" />
        <ElTabPane label="Netstat" name="netstat" />
      </ElTabs>

      <div class="mt-2 flex flex-wrap items-center gap-2">
        <ElInput
          v-if="tool === 'ping' || tool === 'traceroute'"
          v-model="target"
          :placeholder="tool === 'ping' ? '目标 IP 或域名，如 10.88.1.2' : '目标 IP 或域名，如 8.8.8.8'"
          style="width: 300px"
          @keyup.enter="run"
        />
        <ElInput
          v-if="tool === 'tcpdump'"
          v-model="tcpdumpArgs"
          placeholder="tcpdump 参数，如 -i eth0 -c 10 port 8090"
          style="width: 420px"
          @keyup.enter="run"
        />
        <ElInput
          v-if="tool === 'netstat'"
          v-model="netstatArgs"
          placeholder="netstat 参数，默认 -tunap（无 netstat 时使用 ss）"
          style="width: 420px"
          @keyup.enter="run"
        />
        <ElButton type="primary" :loading="running" @click="run">执行</ElButton>
        <ElButton @click="clear">清空</ElButton>
        <span v-if="last" class="text-xs text-gray-400">
          命令：{{ last.command }} ・ 耗时 {{ last.durationMs }}ms
        </span>
      </div>

      <div class="terminal mt-3">
        <div v-if="!result" class="text-gray-400">点击「执行」后显示命令输出</div>
        <template v-else>
          <pre v-if="last?.error" class="mb-2 text-xs text-red-400">{{ last.error }}</pre>
          <pre>{{ result }}</pre>
        </template>
      </div>
    </ElCard>
  </div>
</template>

<script setup lang="ts">
  import { runTool, type ToolResult } from '@/api/agent-host'
  import { ElMessage } from 'element-plus'

  defineOptions({ name: 'AgentSettingsTools' })

  const tool = ref('ping')
  const target = ref('')
  const tcpdumpArgs = ref('')
  const netstatArgs = ref('')
  const running = ref(false)
  const result = ref('')
  const last = ref<ToolResult | null>(null)

  const splitArgs = (s: string) => s.trim().split(/\s+/).filter(Boolean)

  const run = async () => {
    let args: string[] = []
    if (tool.value === 'ping' || tool.value === 'traceroute') {
      if (!target.value.trim()) {
        ElMessage.warning('请输入目标地址')
        return
      }
      args = [target.value.trim()]
    } else if (tool.value === 'tcpdump') {
      args = splitArgs(tcpdumpArgs.value)
    } else {
      args = splitArgs(netstatArgs.value)
    }
    running.value = true
    try {
      const res = await runTool(tool.value, args, 10)
      last.value = res
      result.value = res.output || '（无输出）'
    } finally {
      running.value = false
    }
  }

  const clear = () => {
    result.value = ''
    last.value = null
  }
</script>

<style scoped lang="scss">
  .terminal {
    min-height: 300px;
    max-height: 520px;
    padding: 12px;
    overflow: auto;
    font-size: 12px;
    line-height: 1.55;
    color: #d1e7ff;
    background: #0b1220;
    border-radius: 8px;
    pre {
      white-space: pre-wrap;
      word-break: break-all;
      margin: 0;
      font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
    }
  }
</style>
