<!-- 静态路由：展示系统路由表，新增/修改/删除实时生效并持久化 -->
<template>
  <div class="art-full-height">
    <div class="mb-3 flex items-center justify-between">
      <div>
        <h3 class="text-lg font-semibold">静态路由</h3>
        <p class="mt-1 text-sm text-gray-500">展示系统全部路由表，新增/修改/删除即时生效并写入 netplan 持久化</p>
      </div>
      <div class="flex items-center gap-2">
        <ElButton :loading="loading" @click="load">刷新</ElButton>
        <ElButton type="primary" @click="openAdd">新增路由</ElButton>
      </div>
    </div>

    <ElCard shadow="never">
      <ElTable :data="rows" border stripe size="small" v-loading="loading">
        <ElTableColumn prop="destination" label="目的网段" min-width="160" />
        <ElTableColumn prop="gateway" label="网关" width="150">
          <template #default="{ row }">{{ row.gateway || '-' }}</template>
        </ElTableColumn>
        <ElTableColumn prop="interface" label="出接口" width="140" />
        <ElTableColumn prop="metric" label="优先级" width="90" />
        <ElTableColumn prop="table" label="路由表" width="100" />
        <ElTableColumn prop="protocol" label="协议" width="100" />
        <ElTableColumn label="来源" width="100">
          <template #default="{ row }">
            <ElTag :type="row.managed ? 'success' : 'info'" size="small">{{ row.managed ? '持久化' : '系统' }}</ElTag>
          </template>
        </ElTableColumn>
        <ElTableColumn label="操作" width="140" fixed="right">
          <template #default="{ row }">
            <ElButton link type="primary" @click="openEdit(row)">修改</ElButton>
            <ElButton link type="danger" @click="remove(row)">删除</ElButton>
          </template>
        </ElTableColumn>
      </ElTable>
    </ElCard>

    <ElDialog v-model="dialog" :title="oldRoute ? '修改路由' : '新增路由'" width="560px" destroy-on-close>
      <ElForm :model="form" label-width="100px">
        <ElFormItem label="目的网段" required>
          <ElInput v-model="form.destination" placeholder="如 10.20.0.0/16 或 default" />
        </ElFormItem>
        <ElFormItem label="网关">
          <ElInput v-model="form.gateway" placeholder="如 10.0.0.1，直连路由可留空" />
        </ElFormItem>
        <ElFormItem label="出接口" required>
          <ElSelect v-model="form.interface" filterable allow-create placeholder="选择或输入接口">
            <ElOption v-for="iface in interfaces" :key="iface" :label="iface" :value="iface" />
          </ElSelect>
        </ElFormItem>
        <ElFormItem label="优先级">
          <ElInputNumber v-model="form.metric" :min="0" :max="65535" />
        </ElFormItem>
        <ElFormItem label="路由表">
          <ElInput v-model="form.table" placeholder="main（默认）" />
        </ElFormItem>
        <ElFormItem label="直连(On-Link)">
          <ElSwitch v-model="form.onLink" />
        </ElFormItem>
      </ElForm>
      <template #footer>
        <ElButton @click="dialog = false">取消</ElButton>
        <ElButton type="primary" :loading="saving" @click="submit">保存</ElButton>
      </template>
    </ElDialog>
  </div>
</template>

<script setup lang="ts">
  import {
    fetchRoutes,
    fetchInterfaces,
    addRoute,
    updateRoute,
    deleteRoute,
    type RouteRow
  } from '@/api/agent-host'
  import { ElMessage, ElMessageBox } from 'element-plus'

  defineOptions({ name: 'AgentNetworkRoutes' })

  const rows = ref<RouteRow[]>([])
  const interfaces = ref<string[]>([])
  const loading = ref(false)
  const saving = ref(false)
  const dialog = ref(false)
  const oldRoute = ref<RouteRow | null>(null)
  const form = reactive({ destination: '', gateway: '', interface: '', metric: 0, table: 'main', onLink: false })

  const load = async () => {
    loading.value = true
    try {
      const [r, i] = await Promise.all([fetchRoutes(), fetchInterfaces()])
      rows.value = r.list || []
      interfaces.value = (i.list || []).map((x) => x.name)
    } finally {
      loading.value = false
    }
  }

  const openAdd = () => {
    oldRoute.value = null
    Object.assign(form, { destination: '', gateway: '', interface: '', metric: 0, table: 'main', onLink: false })
    dialog.value = true
  }

  const openEdit = (row: RouteRow) => {
    oldRoute.value = row
    Object.assign(form, {
      destination: row.destination,
      gateway: row.gateway,
      interface: row.interface,
      metric: row.metric,
      table: row.table || 'main',
      onLink: false
    })
    dialog.value = true
  }

  const submit = async () => {
    if (!form.destination.trim() || !form.interface.trim()) {
      ElMessage.warning('目的网段和出接口不能为空')
      return
    }
    saving.value = true
    try {
      const body = {
        destination: form.destination.trim(),
        gateway: form.gateway.trim(),
        interface: form.interface.trim(),
        metric: Number(form.metric) || 0,
        table: form.table.trim() || 'main',
        onLink: form.onLink
      }
      if (oldRoute.value) {
        await updateRoute({ ...body, old: oldRoute.value })
      } else {
        await addRoute(body)
      }
      dialog.value = false
      await load()
    } finally {
      saving.value = false
    }
  }

  const remove = async (row: RouteRow) => {
    await ElMessageBox.confirm(`确定删除路由 ${row.destination} ？`, '提示', { type: 'warning' })
    await deleteRoute(row)
    await load()
  }

  onMounted(load)
</script>
