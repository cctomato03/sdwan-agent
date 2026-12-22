<!-- 连接控制面：查看当前连接，填写控制器地址与入网令牌 -->
<template>
  <div class="art-full-height">
    <div class="mb-3">
      <h3 class="text-lg font-semibold">连接控制面</h3>
      <p class="mt-1 text-sm text-gray-500">
        填写控制器地址与入网令牌，保存后 Agent 自动重启并申请授权
      </p>
    </div>

    <ElRow :gutter="16">
      <ElCol :xs="24" :lg="10">
        <ElCard shadow="never" class="mb-4">
          <template #header><span class="font-medium">当前连接</span></template>
          <ElDescriptions :column="1" border>
            <ElDescriptionsItem label="控制器地址">
              <span class="font-mono">{{ status?.controllerUrl || '未配置' }}</span>
            </ElDescriptionsItem>
            <ElDescriptionsItem label="入网令牌">
              {{ status?.enrollTokenSet ? '已配置' : '未配置' }}
            </ElDescriptionsItem>
            <ElDescriptionsItem label="连接阶段">{{ phaseText }}</ElDescriptionsItem>
            <ElDescriptionsItem label="管理端状态">{{ status?.message || '-' }}</ElDescriptionsItem>
          </ElDescriptions>
          <ElButton class="mt-4" :loading="restarting" @click="restart">仅重启 Agent</ElButton>
          <p class="mt-2 text-xs text-gray-400">
            重启不会修改已保存的配置；设备标识与本地 PIN 保持不变。
          </p>
        </ElCard>
      </ElCol>

      <ElCol :xs="24" :lg="14">
        <ElCard shadow="never" class="mb-4">
          <template #header><span class="font-medium">修改连接</span></template>
          <ElForm label-position="top" @submit.prevent="save">
            <ElFormItem label="控制器地址（含端口）">
              <ElInput
                v-model="controllerUrl"
                placeholder="http://10.0.0.10:8080"
                class="font-mono"
              />
            </ElFormItem>
            <ElFormItem label="入网令牌（只写入本机，不会回显）">
              <ElInput
                v-model="enrollToken"
                type="password"
                show-password
                :placeholder="
                  status?.enrollTokenSet ? '留空表示不修改已保存的令牌' : '首次配置必填'
                "
              />
            </ElFormItem>
            <ElButton type="primary" :loading="saving" @click="save">保存并重新连接</ElButton>
          </ElForm>
          <p class="mt-3 text-xs text-gray-400">
            保存后 Agent 会自动重启并凭令牌申请入网；管理员在管理端「节点管理」审批后隧道自动建立。
            入网令牌由管理员在「节点管理 → 入网令牌」中创建，一次有效。
          </p>
        </ElCard>
      </ElCol>
    </ElRow>
  </div>
</template>

<script setup lang="ts">
  import { ElMessage } from 'element-plus'
  import {
    fetchAgentStatus,
    saveAgentConnection,
    restartAgent,
    type AgentStatus
  } from '@/api/agent'

  defineOptions({ name: 'AgentConnection' })

  const status = ref<AgentStatus | null>(null)
  const controllerUrl = ref('')
  const enrollToken = ref('')
  const saving = ref(false)
  const restarting = ref(false)

  const phaseLabels: Record<string, string> = {
    starting: '启动中',
    enrolling: '入网中',
    ready: '运行中',
    waiting: '等待中',
    blocked: '已阻断',
    error: '异常'
  }
  const phaseText = computed(() => phaseLabels[status.value?.phase || ''] || '未连接')

  const load = async () => {
    status.value = await fetchAgentStatus()
    controllerUrl.value = status.value.controllerUrl || ''
  }

  const save = async () => {
    const url = controllerUrl.value.trim()
    if (!url) {
      ElMessage.warning('请填写控制器地址')
      return
    }
    if (!/^https?:\/\//i.test(url)) {
      ElMessage.warning('控制器地址必须以 http:// 或 https:// 开头')
      return
    }
    saving.value = true
    try {
      await saveAgentConnection(url, enrollToken.value.trim())
      enrollToken.value = ''
    } finally {
      saving.value = false
    }
  }

  const restart = async () => {
    restarting.value = true
    try {
      await restartAgent()
    } finally {
      setTimeout(() => (restarting.value = false), 1500)
    }
  }

  onMounted(load)
</script>
