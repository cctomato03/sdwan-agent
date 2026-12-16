<!-- 桥接口配置：展示系统网桥，通过 netplan 新增/修改/删除 -->
<template>
  <div class="art-full-height">
    <div class="mb-3 flex items-center justify-between">
      <div>
        <h3 class="text-lg font-semibold">桥接口配置</h3>
        <p class="mt-1 text-sm text-gray-500">展示系统网桥地址/网关/状态，并通过 /etc/netplan 持久化配置</p>
      </div>
      <div class="flex items-center gap-2">
        <ElButton :loading="loading" @click="load">刷新</ElButton>
        <ElButton type="primary" @click="openCreate">新增网桥</ElButton>
      </div>
    </div>

    <ElCard shadow="never">
      <ElTable :data="rows" border stripe size="small" v-loading="loading">
        <ElTableColumn prop="name" label="网桥名称" width="140" />
        <ElTableColumn label="状态" width="90">
          <template #default="{ row }">
            <ElTag :type="row.state === 'UP' || row.state === 'unknown' ? 'success' : 'info'" size="small">
              {{ row.state || '-' }}
            </ElTag>
          </template>
        </ElTableColumn>
        <ElTableColumn label="IP 地址" min-width="200">
          <template #default="{ row }">
            <span class="font-mono text-xs">{{ (row.addresses || []).join(', ') || '-' }}</span>
          </template>
        </ElTableColumn>
        <ElTableColumn prop="gateway" label="网关地址" width="150" />
        <ElTableColumn label="成员接口" min-width="160">
          <template #default="{ row }">{{ (row.interfaces || []).join(', ') || '-' }}</template>
        </ElTableColumn>
        <ElTableColumn label="操作" width="150" fixed="right">
          <template #default="{ row }">
            <ElButton link type="primary" @click="openEdit(row)">配置</ElButton>
            <ElButton link type="danger" @click="remove(row)">删除</ElButton>
          </template>
        </ElTableColumn>
      </ElTable>
    </ElCard>

    <ElDialog v-model="dialog" :title="editing ? '配置网桥' : '新增网桥'" width="720px" destroy-on-close>
      <ElForm :model="form" label-width="110px">
        <ElFormItem label="网桥名称" required>
          <ElInput v-model="form.name" :disabled="editing" placeholder="如 br0" />
        </ElFormItem>
        <ElFormItem label="成员接口">
          <ElSelect v-model="form.interfaces" multiple filterable allow-create placeholder="选择加入网桥的物理接口">
            <ElOption v-for="iface in interfaceOptions" :key="iface" :label="iface" :value="iface" />
          </ElSelect>
        </ElFormItem>
        <ElFormItem label="DHCP4">
          <ElSwitch v-model="form.dhcp4" />
        </ElFormItem>
        <ElFormItem label="静态地址">
          <ElInput v-model="form.addresses" type="textarea" :rows="2" placeholder="每行一个，如 192.168.10.1/24" />
        </ElFormItem>
        <ElFormItem label="网关">
          <ElInput v-model="form.gateway" placeholder="如 192.168.10.254" />
        </ElFormItem>
        <ElFormItem label="DNS">
          <ElInput v-model="form.dns" placeholder="多个用逗号分隔" />
        </ElFormItem>
        <ElFormItem label="MTU">
          <ElInputNumber v-model="form.mtu" :min="0" :max="9000" />
        </ElFormItem>
        <ElFormItem label="STP">
          <ElSwitch v-model="form.stp" />
          <span class="ml-2 text-xs text-gray-400">生成树协议，避免桥接环路</span>
        </ElFormItem>
        <ElFormItem label="转发延迟">
          <ElInputNumber v-model="form.forwardDelay" :min="0" :max="30" />
          <span class="ml-2 text-xs text-gray-400">秒</span>
        </ElFormItem>
        <ElFormItem label="高级参数">
          <ElInput v-model="form.advanced" type="textarea" :rows="8" class="font-mono" />
          <div class="mt-1 text-xs text-gray-400">可填写 netplan bridge 的任意参数（parameters、routes、routing-policy 等）</div>
        </ElFormItem>
      </ElForm>
      <template #footer>
        <ElButton @click="dialog = false">取消</ElButton>
        <ElButton type="primary" :loading="saving" @click="save">保存并生效</ElButton>
      </template>
    </ElDialog>
  </div>
</template>

<script setup lang="ts">
  import {
    fetchBridges,
    fetchInterfaces,
    saveBridge,
    deleteBridge,
    type BridgeRow
  } from '@/api/agent-host'
  import { ElMessage, ElMessageBox } from 'element-plus'

  defineOptions({ name: 'AgentNetworkBridges' })

  const rows = ref<BridgeRow[]>([])
  const interfaceOptions = ref<string[]>([])
  const loading = ref(false)
  const saving = ref(false)
  const dialog = ref(false)
  const editing = ref(false)

  const form = reactive({
    name: '',
    interfaces: [] as string[],
    dhcp4: false,
    addresses: '',
    gateway: '',
    dns: '',
    mtu: undefined as number | undefined,
    stp: false,
    forwardDelay: 15,
    advanced: '{}'
  })

  const load = async () => {
    loading.value = true
    try {
      const [b, i] = await Promise.all([fetchBridges(), fetchInterfaces()])
      rows.value = b.list || []
      interfaceOptions.value = (i.list || []).filter((x) => x.physical).map((x) => x.name)
    } finally {
      loading.value = false
    }
  }

  const openCreate = () => {
    editing.value = false
    Object.assign(form, {
      name: '',
      interfaces: [],
      dhcp4: false,
      addresses: '',
      gateway: '',
      dns: '',
      mtu: undefined,
      stp: false,
      forwardDelay: 15,
      advanced: '{}'
    })
    dialog.value = true
  }

  const openEdit = (row: BridgeRow) => {
    editing.value = true
    const cfg = row.config || {}
    const params = (cfg.parameters as Record<string, any> | undefined) || {}
    const ns = (cfg.nameservers as Record<string, any> | undefined)?.addresses || []
    Object.assign(form, {
      name: row.name,
      interfaces: Array.isArray(cfg.interfaces) ? [...cfg.interfaces] : [...(row.interfaces || [])],
      dhcp4: Boolean(cfg.dhcp4),
      addresses: Array.isArray(cfg.addresses) ? cfg.addresses.join('\n') : '',
      gateway: String(cfg.gateway4 || ''),
      dns: Array.isArray(ns) ? ns.join(',') : '',
      mtu: cfg.mtu ? Number(cfg.mtu) : undefined,
      stp: Boolean(params.stp),
      forwardDelay: params['forward-delay'] ? Number(params['forward-delay']) : 15,
      advanced: JSON.stringify(cfg, null, 2)
    })
    dialog.value = true
  }

  const buildConfig = () => {
    let cfg: Record<string, any> = {}
    try {
      cfg = JSON.parse(form.advanced || '{}')
    } catch {
      throw new Error('高级参数不是合法 JSON')
    }
    cfg.interfaces = [...form.interfaces]
    cfg.dhcp4 = form.dhcp4
    const addresses = form.addresses
      .split(/[\n,]/)
      .map((v) => v.trim())
      .filter(Boolean)
    if (addresses.length) cfg.addresses = addresses
    else delete cfg.addresses
    if (form.gateway.trim()) cfg.gateway4 = form.gateway.trim()
    else delete cfg.gateway4
    const dns = form.dns
      .split(/[,\s]/)
      .map((v) => v.trim())
      .filter(Boolean)
    if (dns.length) cfg.nameservers = { addresses: dns }
    else delete cfg.nameservers
    if (form.mtu) cfg.mtu = Number(form.mtu)
    else delete cfg.mtu
    cfg.parameters = { ...(cfg.parameters || {}), stp: form.stp, 'forward-delay': form.forwardDelay }
    return cfg
  }

  const save = async () => {
    if (!form.name.trim()) {
      ElMessage.warning('请填写网桥名称')
      return
    }
    saving.value = true
    try {
      await saveBridge(form.name.trim(), buildConfig())
      dialog.value = false
      await load()
    } catch (e: any) {
      ElMessage.error(e?.message || '保存失败')
    } finally {
      saving.value = false
    }
  }

  const remove = async (row: BridgeRow) => {
    await ElMessageBox.confirm(`确定删除网桥 ${row.name}？`, '提示', { type: 'warning' })
    await deleteBridge(row.name)
    await load()
  }

  onMounted(load)
</script>
