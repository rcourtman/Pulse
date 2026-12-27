"""Production shell dependencies shared by boot writer and removal controls."""

BOOT_FILTER = (
    "portable_path_uid", "nas_agent_removal_file_safe",
    "validate_nas_agent_boot_text", "filter_nas_agent_boot_file",
)
QNAP_WRITER = ("render_qnap_autorun_block", "append_qnap_autorun_block")
UNRAID_WRITER = ("render_unraid_go_launch", "unraid_go_syntax_complete", "write_unraid_go_entry")
BOOT_EMITTERS = (*BOOT_FILTER, *QNAP_WRITER, *UNRAID_WRITER)


def writer_definitions(source, names):
    result = []
    for name in (*BOOT_FILTER, *names):
        marker = name + "() {"
        if source.count(marker) != 1:
            raise ValueError("missing or ambiguous production function: " + name)
        result.append(marker + source.split(marker, 1)[1].split("\n}\n", 1)[0] + "\n}\n")
    return "\n".join(result)
