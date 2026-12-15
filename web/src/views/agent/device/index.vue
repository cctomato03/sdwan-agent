<!-- 本地设备：系统信息与网卡列表 -->
<template>
  <div class="art-full-height">
    <div class="mb-3 flex items-center justify-between">
      <div>
        <h3 class="text-lg font-semibold">本地设备</h3>
        <p class="mt-1 text-sm text-gray-500">查看盒子系统信息与网卡状态</p>
      </div>
      <ElButton :loading="loading" @click="load">刷新</ElButton>
    </div>

    <ElRow :gutter="16">
      <ElCol :xs="24" :lg="8">
        <ElCard shadow="never" class="mb-4">
          <template #header><span class="font-medium">系统信息</span></template>
          <ElDescriptions :column="1" border>
            <ElDescriptionsItem label="主机名">{{ dev?.hostname || '-' }}</ElDescriptionsItem>
            <ElDescriptionsItem label="操作系统">{{ dev?.os || '-' }}</ElDescriptionsItem>
            <ElDescriptionsItem label="CPU 架构">{{ dev?.arch || '-' }}</ElDescriptionsItem>
            <ElDescriptionsItem label="内核版本">
              <span class="font-mono text-xs">{{ dev?.kernel || '-' }}</span>
            </ElDescriptionsItem>
            <ElDescriptionsItem label="运行时长">{{ dev?.uptime || '-' }}</ElDescriptionsItem>
          </ElDescriptions>
        </ElCard>
      </ElCol>

      <ElCol :xs="24" :lg="16">
        <ElCard shadow="never" class="mb-4">
          <template #header><span class="font-medium">网卡列表</span></template>
          <ElTable :data="interfaces" border stripe>
            <ElTableColumn prop="name" label="网卡" width="160" />
            <ElTableColumn label="状态" width="100">
              <template #default="{ row }">
                <ElTag :type="row.up ? 'success' : 'info'" size="small">
                  {{ row.up ? 'UP' : 'DOWN' }}
                </ElTag>
              </template>
            </ElTableColumn>
            <ElTableColumn label="地址">
              <template #default="{ row }">
                <span class="font-mono text-xs">{{ (row.addresses || []).join('  ') || '-' }}</span>
              </template>
            </ElTableColumn>
          </ElTable>
          <p class="mt-3 text-xs text-gray-400">
            主用/备用链路、隧道接口（sdw*）由 Agent 自动管理；此处仅展示本机网络状态，用于现场排查。
          </p>
        </ElCard>
      </ElCol>
    </ElRow>
  </div>
</template>

<script setup lang="ts">
  import { fetchAgentDevice, type AgentDevice } from '@/api/agent'

  defineOptions({ name: 'AgentDevice' })

  const dev = ref<AgentDevice | null>(null)
  const loading = ref(false)
  const interfaces = computed(() => dev.value?.interfaces || [])

  const load = async () => {
    loading.value = true
    try {
      dev.value = await fetchAgentDevice()
    } finally {
      loading.value = false
    }
  }

  onMounted(load)
</script>
