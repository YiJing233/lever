package app.lever.mobile.ui.agents

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import app.lever.mobile.model.*
import app.lever.mobile.store.LeverStore
import app.lever.mobile.theme.LeverTheme
import app.lever.mobile.theme.MonoCodeFamily
import kotlinx.coroutines.launch

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun AgentProfileSheet(
    device: DeviceInfo,
    agent: ArchiveRecord,
    store: LeverStore,
    onDismiss: () -> Unit,
) {
    val colors = LeverTheme.colors
    val scope = rememberCoroutineScope()
    val canEdit = device.node?.supportsAgentManage == true

    var name by remember(agent.id) { mutableStateOf(agent.title.orEmpty()) }
    var description by remember(agent.id) { mutableStateOf(agent.description.orEmpty()) }
    var instructions by remember(agent.id) { mutableStateOf(agent.instructions.orEmpty()) }
    var acceptDelegations by remember(agent.id) { mutableStateOf(agent.acceptDelegations != false) }
    var allowRemoteDelegation by remember(agent.id) { mutableStateOf(agent.allowRemoteDelegation != false) }
    var saving by remember { mutableStateOf(false) }

    ModalBottomSheet(
        onDismissRequest = onDismiss,
        containerColor = colors.canvas,
        sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true),
    ) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .fillMaxHeight(0.86f)
                .verticalScroll(rememberScrollState())
                .padding(horizontal = 16.dp)
                .padding(bottom = 28.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            Row(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.SpaceBetween,
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Text("Agent 配置", style = MaterialTheme.typography.titleMedium, color = colors.inkPrimary)
                if (canEdit) {
                    TextButton(
                        enabled = !saving && name.isNotBlank(),
                        onClick = {
                            saving = true
                            scope.launch {
                                val res = store.updateAgentProfile(
                                    device.id,
                                    agent.id,
                                    PeerAgentEditBody(
                                        updatedAt = agent.updatedAt,
                                        name = name.trim(),
                                        description = description.trim(),
                                        instructions = instructions,
                                        acceptDelegations = acceptDelegations,
                                        allowRemoteDelegation = allowRemoteDelegation,
                                    ),
                                )
                                saving = false
                                if (res.isSuccess) onDismiss()
                            }
                        },
                    ) { Text(if (saving) "保存中…" else "保存", color = colors.inkPrimary, fontWeight = FontWeight.SemiBold) }
                }
            }

            if (!canEdit) {
                Text(
                    text = "当前设备未开放管理员权限（admin），以下配置为只读展示。",
                    style = MaterialTheme.typography.bodySmall,
                    color = colors.inkTertiary,
                    modifier = Modifier
                        .fillMaxWidth()
                        .clip(RoundedCornerShape(10.dp))
                        .background(colors.surfaceInset)
                        .padding(10.dp),
                )
            }

            OutlinedTextField(
                value = name,
                onValueChange = { if (canEdit) name = it },
                readOnly = !canEdit,
                label = { Text("名称") },
                singleLine = true,
                modifier = Modifier.fillMaxWidth(),
                shape = RoundedCornerShape(12.dp),
            )
            OutlinedTextField(
                value = description,
                onValueChange = { if (canEdit) description = it },
                readOnly = !canEdit,
                label = { Text("简介") },
                minLines = 2,
                maxLines = 4,
                modifier = Modifier.fillMaxWidth(),
                shape = RoundedCornerShape(12.dp),
            )
            OutlinedTextField(
                value = instructions,
                onValueChange = { if (canEdit) instructions = it },
                readOnly = !canEdit,
                label = { Text("系统指令") },
                minLines = 3,
                maxLines = 8,
                modifier = Modifier.fillMaxWidth(),
                shape = RoundedCornerShape(12.dp),
            )

            // Workspace Roots
            val roots = agent.workspaceRoots.orEmpty()
            if (roots.isNotEmpty()) {
                Column(
                    modifier = Modifier
                        .fillMaxWidth()
                        .clip(RoundedCornerShape(12.dp))
                        .background(colors.surface)
                        .border(0.5.dp, colors.hairline, RoundedCornerShape(12.dp))
                        .padding(12.dp),
                    verticalArrangement = Arrangement.spacedBy(4.dp),
                ) {
                    Text("关联目录", style = MaterialTheme.typography.labelMedium, color = colors.inkSecondary)
                    roots.forEach { r ->
                        Text(r.path, fontFamily = MonoCodeFamily, fontSize = 12.sp, color = colors.inkPrimary)
                    }
                }
            }

            // Delegation switches
            Column(
                modifier = Modifier
                    .fillMaxWidth()
                    .clip(RoundedCornerShape(12.dp))
                    .background(colors.surface)
                    .border(0.5.dp, colors.hairline, RoundedCornerShape(12.dp))
                    .padding(horizontal = 12.dp, vertical = 6.dp),
            ) {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.SpaceBetween,
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Text("接受其他 Agent 委派", style = MaterialTheme.typography.bodyMedium, color = colors.inkPrimary)
                    Switch(checked = acceptDelegations, onCheckedChange = { if (canEdit) acceptDelegations = it }, enabled = canEdit)
                }
                HorizontalDivider(color = colors.hairline, thickness = 0.5.dp)
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.SpaceBetween,
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Text("允许跨设备远程委派", style = MaterialTheme.typography.bodyMedium, color = colors.inkPrimary)
                    Switch(checked = allowRemoteDelegation, onCheckedChange = { if (canEdit) allowRemoteDelegation = it }, enabled = canEdit)
                }
            }
        }
    }
}
