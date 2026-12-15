import asyncio
import os
import socket
import subprocess
import sys
import time

from mcp import ClientSession
from mcp.client.streamable_http import streamablehttp_client
from mcp.server.fastmcp import FastMCP
from mcp.shared.exceptions import McpError


def serve(name, port):
    server = FastMCP(name, host="127.0.0.1", port=port, stateless_http=True, json_response=True)

    @server.tool()
    def lookup(query: str) -> str:
        return name + "-" + query

    @server.tool()
    def private() -> str:
        return "hidden"

    server.run(transport="streamable-http")


async def test():
    headers = {"Authorization": "Bearer " + os.environ["CLIENT_TOKEN"]}
    async with streamablehttp_client("http://127.0.0.1:3133/mcp", headers=headers) as (rx, tx, _):
        async with ClientSession(rx, tx) as session:
            await session.initialize()
            tools = await session.list_tools()
            assert [t.name for t in tools.tools] == ["docs__lookup", "notes__lookup"]
            for name in ["docs", "notes"]:
                result = await session.call_tool(name + "__lookup", {"query": "fixture"})
                assert result.content[0].text == name + "-fixture"
            for tool in ["docs__private", "unknown__lookup"]:
                try:
                    await session.call_tool(tool, {})
                except McpError:
                    continue
                raise AssertionError(tool)
            print("MCP SDK listing, calls and denials passed")


if __name__ == "__main__":
    if len(sys.argv) > 1:
        serve(sys.argv[1], int(sys.argv[2]))
    else:
        children = []
        try:
            for name, port in [("docs", 8101), ("notes", 8102)]:
                child = subprocess.Popen([sys.executable, __file__, name, str(port)], env={"PATH": os.environ["PATH"]})
                children.append(child)
                for _ in range(100):
                    if child.poll() is not None:
                        raise RuntimeError("fixture exited")
                    try:
                        with socket.create_connection(("127.0.0.1", port)):
                            break
                    except OSError:
                        time.sleep(0.1)
            asyncio.run(test())
        finally:
            for child in children:
                child.terminate()
                child.wait()
