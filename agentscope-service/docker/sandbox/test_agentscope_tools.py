import unittest

import agentscope_tools


class SandboxToolChannelTest(unittest.TestCase):
    def test_custom_pagination_helper_is_removed(self):
        self.assertFalse(hasattr(agentscope_tools, "fetch_all"))
        self.assertFalse(hasattr(agentscope_tools, "read_page"))

    def test_generic_tool_channel_remains(self):
        self.assertTrue(callable(agentscope_tools.list_tools))
        self.assertTrue(callable(agentscope_tools.get_tool))
        self.assertTrue(callable(agentscope_tools.call_tool))

    def test_get_tool_reads_schema_from_list_tools(self):
        tools = [
            {
                "name": "demo__whoami",
                "description": "current user",
                "inputSchema": {"type": "object", "properties": {}},
            }
        ]
        found = agentscope_tools.get_tool("demo__whoami", tools=tools)
        self.assertEqual(found["description"], "current user")
        self.assertEqual(found["inputSchema"]["type"], "object")


if __name__ == "__main__":
    unittest.main()
