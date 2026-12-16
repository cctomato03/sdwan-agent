<!-- 网络状态：直接展示 ifconfig 命令原始输出 -->
<template>
  <div class="art-full-height">
    <div class="mb-3 flex items-center justify-between">
      <div>
        <h3 class="text-lg font-semibold">网络状态</h3>
        <p class="mt-1 text-sm text-gray-500">直接显示系统 {{ data?.command || 'ifconfig' }} 命令返回结果</p>
      </div>
      <ElButton :loading="loading" @click="load">刷新</ElButton>
    </div>

    <ElCard shadow="never">
      <template #header>
        <div class="flex items-center justify-between">
          <span class="font-medium">{{ data?.command || 'ifconfig' }} 输出</span>
          <span class="text-xs text-gray-400">刷新时间：{{ data?.time || '-' }}</span>
        </div>
      </template>
      <pre class="ifconfig">{{ data?.output || '加载中…' }}</pre>
    </ElCard>
  </div>
</template>

<script setup lang="ts">
  import { fetchNetworkStatus } from '@/api/agent-host'

  defineOptions({ name: 'AgentSettingsStatus' })

  const loading = ref(false)
  const data = ref<{ command: string; output: string; time: string } | null>(null)

  const load = async () => {
    loading.value = true
    try {
      data.value = await fetchNetworkStatus()
    } finally {
      loading.value = false
    }
  }

  onMounted(load)
</script>

<style scoped lang="scss">
  .ifconfig {
    max-height: 640px;
    padding: 12px;
    margin: 0;
    overflow: auto;
    font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
    font-size: 12px;
    line-height: 1.6;
    color: #1f2937;
    white-space: pre-wrap;
    word-break: break-all;
    background: #f8fafc;
    border-radius: 8px;
  }
</style>
